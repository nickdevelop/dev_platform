// Package projects implements the platform's project records and the safe
// lifecycle of the managed project directories: register, create, rename,
// move and unregister.
//
// Every filesystem operation acts on the canonical path returned by
// paths.Resolve; raw user input is never re-derived into a path after
// canonicalization. Record changes run in GORM transactions and no target is
// ever overwritten. Most operations change the filesystem first and update the
// record after; the compensating direction differs per operation (create removes
// the new directory on a failed insert, relocate moves it back on a failed
// update).
//
// The platform never deletes a project directory. Unregister removes only the
// platform's records: it first stops every live agent instance of the project
// (aborting if any stop fails), then removes the project's instances, sessions,
// backend configs and the project record in one transaction. The directory on
// disk is left untouched.
package projects

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"devplatform/internal/app/paths"
	"devplatform/internal/core/platform"
)

var (
	// ErrInvalidName reports a project name that is empty, reserved, or
	// contains a path separator or NUL byte.
	ErrInvalidName = errors.New("projects: invalid project name")
	// ErrProjectNotFound reports that no project record with the given id
	// exists.
	ErrProjectNotFound = errors.New("projects: project not found")
	// ErrProjectExists reports that the directory is already registered.
	ErrProjectExists = errors.New("projects: path already registered")
	// ErrDirectoryMissing reports that the project directory (or the parent
	// of a requested target) does not exist.
	ErrDirectoryMissing = errors.New("projects: directory does not exist")
	// ErrNotDirectory reports a path that exists but is not a directory.
	ErrNotDirectory = errors.New("projects: path is not a directory")
	// ErrTargetExists reports that the rename/move target already exists; the
	// platform never overwrites it.
	ErrTargetExists = errors.New("projects: target path already exists")
	// ErrInvalidTarget reports a target inside the source directory, which
	// cannot be a valid move destination.
	ErrInvalidTarget = errors.New("projects: invalid target path")
	// ErrConfirmationMismatch reports that the caller's typed confirmation did
	// not match the project's current name.
	ErrConfirmationMismatch = errors.New("projects: confirmation does not match project name")
	// ErrPathChanged reports that a stored project path no longer resolves to
	// itself inside an authorized root — for example because a path component
	// was replaced by a symlink, or the authorizing root was removed. The path
	// is refused rather than mutated.
	ErrPathChanged = errors.New("projects: stored project path is no longer authorized or canonical")
	// ErrInstanceStop reports that unregistering was refused because the
	// project's live agent instances could not all be stopped. Nothing is
	// removed in that case.
	ErrInstanceStop = errors.New("projects: stopping project instances failed")
	// ErrRollbackFailed reports that a directory was moved but its record could
	// not be updated and the compensating move back also failed.
	ErrRollbackFailed = errors.New("projects: failed to roll back directory move after a record update failure")
	// ErrFileNotFound reports that the requested file does not exist.
	ErrFileNotFound = errors.New("projects: file not found")
	// ErrPathEscaped reports that the requested path escapes the project root.
	ErrPathEscaped = errors.New("projects: path escapes project root")
	// ErrNotGitRepo reports that the project directory is not a git work tree.
	ErrNotGitRepo = errors.New("projects: not a git repository")
	// ErrNotGitRoot reports that the project directory sits inside a git
	// repository but is not its top level. Creating a worktree from a
	// subdirectory would place the default directory inside the repository, so
	// it is refused with its own code: the fix (register the repository root)
	// is nothing like the fix for a directory that is not a repository at all.
	ErrNotGitRoot = errors.New("projects: project directory is not the repository root")
	// ErrEmptyCommitMessage reports that a commit was attempted with an empty message.
	ErrEmptyCommitMessage = errors.New("projects: commit message cannot be empty")
	// ErrGitOperationFailed reports that a git CLI operation failed.
	ErrGitOperationFailed = errors.New("projects: git operation failed")
	// ErrInvalidBranchName reports an invalid git branch name.
	ErrInvalidBranchName = errors.New("projects: invalid branch name")
	// ErrSystemProjectProtected reports an attempt to modify or remove a
	// platform-managed system project.
	ErrSystemProjectProtected = errors.New("projects: system project cannot be modified or removed")
)

// Project is the JSON-stable API representation of a managed project. GORM
// models are never serialized directly.
type Project struct {
	ID        uint   `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	SystemKey string `json:"systemKey,omitempty"`
	// IsGit reports that the project root carries git metadata (a .git
	// directory or the .git file of a linked worktree). It is a cheap
	// marker; GitInfo carries the detailed branch/dirty state.
	IsGit bool `json:"isGit"`
}

// InstanceStopper stops every live agent instance of one project. The
// instances package implements it. It is injected by the composition root
// because instances already depends on projects. An implementation must not
// call back into this Service.
type InstanceStopper interface {
	StopProjectInstances(ctx context.Context, projectID uint) error
	// StopProjectWorktreeInstances stops every live agent instance scoped to
	// one worktree. It is used before the worktree directory is removed.
	StopProjectWorktreeInstances(ctx context.Context, projectID, worktreeID uint) error
}

// previewTicketInfo holds metadata for a short-lived file preview ticket.
type previewTicketInfo struct {
	projectID  uint
	worktreeID uint
	expiresAt  time.Time
}

// Service manages project records and their directories. All operations are
// serialized by mu so two concurrent requests can never both observe a free
// target and race the filesystem, and so an unregister cannot interleave with
// a start that is resolving the same project.
type Service struct {
	repo Repository
	// renamePath renames a directory. It defaults to os.Rename and is a test
	// seam for exercising failure/compensation paths.
	renamePath func(oldpath, newpath string) error
	// stopper stops a project's live instances before it is unregistered.
	stopper InstanceStopper
	mu      sync.Mutex

	previewMu      sync.RWMutex
	previewTickets map[string]previewTicketInfo
}

// NewService builds the project service over the platform database. The
// instance stopper is wired afterwards with SetInstanceStopper, because the
// instance service itself is built from this Service.
func NewService(db *gorm.DB) *Service {
	return NewServiceWithRepository(NewGORMRepository(db))
}

// NewServiceWithRepository builds the project service over a custom repository.
func NewServiceWithRepository(repo Repository) *Service {
	return &Service{
		repo:           repo,
		renamePath:     os.Rename,
		previewTickets: make(map[string]previewTicketInfo),
	}
}

// SetInstanceStopper installs the component that stops a project's live
// instances. The composition root calls it once, before serving requests.
func (s *Service) SetInstanceStopper(stopper InstanceStopper) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopper = stopper
}

// EnsureSystemProject idempotently creates the backing directory and ensures
// a hidden platform-managed system project row exists for systemKey.
func (s *Service) EnsureSystemProject(systemKey, name, dir string) (Project, error) {
	systemKey = strings.TrimSpace(systemKey)
	name = strings.TrimSpace(name)
	if systemKey == "" {
		return Project{}, fmt.Errorf("%w: system key is empty", ErrInvalidName)
	}
	if err := validateName(name); err != nil {
		return Project{}, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Project{}, fmt.Errorf("projects: create system project directory %q: %w", dir, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	resolved, err := s.resolveExistingDirectory(dir)
	if err != nil {
		return Project{}, err
	}
	proj, err := s.repo.UpsertSystemProject(systemKey, name, resolved)
	if err != nil {
		return Project{}, err
	}
	proj.IsGit = isGitProject(proj.Path)
	return proj, nil
}

// GetSystemProject returns the system project identified by systemKey.
func (s *Service) GetSystemProject(systemKey string) (Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	proj, err := s.repo.GetBySystemKey(strings.TrimSpace(systemKey))
	if err != nil {
		return Project{}, err
	}
	proj.IsGit = isGitProject(proj.Path)
	return proj, nil
}

// List returns the registered projects in creation order.
func (s *Service) List() ([]Project, error) {
	list, err := s.repo.List()
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].IsGit = isGitProject(list[i].Path)
	}
	return list, nil
}

// GetDisplayConfig returns the sidebar order and visibility configuration for projects.
func (s *Service) GetDisplayConfig() (DisplayConfig, error) {
	return s.repo.GetDisplayConfig()
}

// SetDisplayConfig updates the sidebar order and visibility configuration for projects.
func (s *Service) SetDisplayConfig(cfg DisplayConfig) error {
	return s.repo.SetDisplayConfig(cfg)
}

// Register records an existing directory under an authorized workspace root.
// The directory is never modified; the canonical path is stored and the name
// is derived from the directory's basename. A directory already registered is
// rejected with ErrProjectExists.
func (s *Service) Register(input string) (Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	resolved, err := s.resolve(input)
	if err != nil {
		return Project{}, err
	}
	if err := s.requireDirectory(resolved); err != nil {
		return Project{}, err
	}

	return s.insertProject(resolved, filepath.Base(resolved))
}

// Create creates a new project directory named name under the authorized
// parent directory parentInput. The name must be a single safe path element;
// the target is derived from the canonical parent and that validated name. An
// existing target is never overwritten.
func (s *Service) Create(parentInput, name string) (Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := validateName(name); err != nil {
		return Project{}, err
	}
	parent, err := s.resolveExistingDirectory(parentInput)
	if err != nil {
		return Project{}, err
	}

	target := filepath.Join(parent, name)
	if err := os.Mkdir(target, 0o755); err != nil {
		if errors.Is(err, os.ErrExist) {
			return Project{}, fmt.Errorf("%w: %q", ErrTargetExists, target)
		}
		return Project{}, fmt.Errorf("projects: create directory %q: %w", target, err)
	}

	p, err := s.insertProject(target, name)
	if err != nil {
		// The directory was created by this call; remove it so a failed
		// record insert does not leave an unmanaged directory behind.
		_ = os.Remove(target)
		return Project{}, err
	}
	return p, nil
}

// Rename renames the project directory within its current parent. The typed
// confirmation must match the project's current name. An existing target is
// never overwritten.
func (s *Service) Rename(id uint, name, confirmName string) (Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row, err := s.load(id)
	if err != nil {
		return Project{}, err
	}
	if row.SystemKey != "" {
		return Project{}, ErrSystemProjectProtected
	}
	if err := confirmNameMatches(row, confirmName); err != nil {
		return Project{}, err
	}
	if err := s.authorizeStoredPath(row.Path); err != nil {
		return Project{}, err
	}
	if err := validateName(name); err != nil {
		return Project{}, err
	}
	if err := s.requireDirectory(row.Path); err != nil {
		return Project{}, err
	}

	target, err := s.resolve(filepath.Join(filepath.Dir(row.Path), name))
	if err != nil {
		return Project{}, err
	}
	if target == row.Path {
		return row, nil
	}
	return s.relocate(row, target, name)
}

// UpdateName updates only the project's display name without touching the
// filesystem directory or stopping live instances.
func (s *Service) UpdateName(id uint, name string) (Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	name = strings.TrimSpace(name)
	if err := validateName(name); err != nil {
		return Project{}, err
	}
	row, err := s.load(id)
	if err != nil {
		return Project{}, err
	}
	if row.SystemKey != "" {
		return Project{}, ErrSystemProjectProtected
	}
	if row.Name == name {
		return row, nil
	}
	updated, err := s.repo.Update(row.ID, name, row.Path)
	if err != nil {
		return Project{}, err
	}
	updated.IsGit = isGitProject(updated.Path)
	return updated, nil
}

// Move moves the project directory to the authorized destination path. The
// typed confirmation must match the project's current name. An existing
// destination, or one inside the source directory, is rejected.
func (s *Service) Move(id uint, destinationInput, confirmName string) (Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row, err := s.load(id)
	if err != nil {
		return Project{}, err
	}
	if row.SystemKey != "" {
		return Project{}, ErrSystemProjectProtected
	}
	if err := confirmNameMatches(row, confirmName); err != nil {
		return Project{}, err
	}
	if err := s.authorizeStoredPath(row.Path); err != nil {
		return Project{}, err
	}
	if err := s.requireDirectory(row.Path); err != nil {
		return Project{}, err
	}

	destination, err := s.resolve(destinationInput)
	if err != nil {
		return Project{}, err
	}
	if destination == row.Path {
		return row, nil
	}
	if pathWithin(row.Path, destination) {
		return Project{}, fmt.Errorf("%w: %q is inside the source %q", ErrInvalidTarget, destination, row.Path)
	}
	parent := filepath.Dir(destination)
	if err := s.requireDirectory(parent); err != nil {
		return Project{}, err
	}
	return s.relocate(row, destination, filepath.Base(destination))
}

// ResolveDirectory loads the project with the given id, re-canonicalizes its
// stored path, checks that the directory still exists, and returns the
// canonical directory the project currently occupies. It is the gate the agent
// instance lifecycle uses to turn a project id into a working directory: an
// unknown project, a symlinked path whose canonical form changed, or a missing
// directory all fail rather than yield a directory the platform must not touch.
func (s *Service) ResolveDirectory(id uint) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row, err := s.load(id)
	if err != nil {
		return "", err
	}
	if err := s.authorizeStoredPath(row.Path); err != nil {
		return "", err
	}
	if err := s.requireDirectory(row.Path); err != nil {
		return "", err
	}
	return row.Path, nil
}

// Unregister removes the project from the platform. It is the only way a
// project leaves the platform, and it never touches the directory on disk.
//
// Live agent instances are stopped first. If any stop fails the call returns
// ErrInstanceStop and nothing is removed, so the caller can retry. The record
// removal then runs in one transaction that also drops the project's instances,
// sessions and backend configs; see removeProject.
func (s *Service) Unregister(ctx context.Context, id uint) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	row, err := s.load(id)
	if err != nil {
		return err
	}
	if row.SystemKey != "" {
		return ErrSystemProjectProtected
	}
	if s.stopper == nil {
		return fmt.Errorf("%w: no instance stopper is configured", ErrInstanceStop)
	}
	if err := s.stopper.StopProjectInstances(ctx, id); err != nil {
		return fmt.Errorf("%w: %v", ErrInstanceStop, err)
	}
	return s.removeProject(id)
}

// relocate moves the directory at row.Path to target and updates the record.
// The target must not exist. If the record update fails, the directory is
// moved back so the record never points at a location that changed silently;
// if that compensating move also fails the call reports ErrRollbackFailed with
// both affected paths rather than discarding the error.
func (s *Service) relocate(row Project, target, name string) (Project, error) {
	if _, err := os.Lstat(target); err == nil {
		return Project{}, fmt.Errorf("%w: %q", ErrTargetExists, target)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Project{}, fmt.Errorf("projects: inspect target %q: %w", target, err)
	}

	if err := s.renamePath(row.Path, target); err != nil {
		return Project{}, fmt.Errorf("projects: move %q to %q: %w", row.Path, target, err)
	}

	previous := row.Path
	updated, err := s.repo.Update(row.ID, name, target)
	if err != nil {
		if rollbackErr := s.renamePath(target, previous); rollbackErr != nil {
			return Project{}, fmt.Errorf("%w: directory now at %q but record %d still points at %q (%v); record update error: %v",
				ErrRollbackFailed, target, row.ID, previous, rollbackErr, err)
		}
		return Project{}, err
	}
	updated.IsGit = isGitProject(updated.Path)
	return updated, nil
}

// insertProject records a directory as a project in its own transaction.
func (s *Service) insertProject(path, name string) (Project, error) {
	p, err := s.repo.Create(name, path)
	if err != nil {
		return Project{}, err
	}
	p.IsGit = isGitProject(p.Path)
	return p, nil
}

// removeProject deletes a project and everything the platform owns for it.
func (s *Service) removeProject(id uint) error {
	return s.repo.RemoveProject(id)
}

// Get returns the project record with the given id.
func (s *Service) Get(id uint) (Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load(id)
}

// load reads the project record with the given id.
func (s *Service) load(id uint) (Project, error) {
	p, err := s.repo.Get(id)
	if err != nil {
		return Project{}, err
	}
	p.IsGit = isGitProject(p.Path)
	return p, nil
}

// isGitProject reports whether the project root carries git metadata. A linked
// worktree has a .git file rather than a directory, so Lstat is the correct
// probe. Detailed git failures still surface through GitInfo and git commands.
func isGitProject(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Lstat(filepath.Join(path, ".git"))
	return err == nil
}

// resolve canonicalizes input into the absolute path to operate on. The
// platform no longer confines paths to authorized roots; it still rejects
// relative, ambiguous, or unresolvable input.
func (s *Service) resolve(input string) (string, error) {
	return paths.Resolve(input)
}

// authorizeStoredPath re-canonicalizes a path already stored in the database
// before it is mutated. It requires the canonical resolution to be unchanged,
// so a stored path whose components were replaced by symlinks is rejected
// instead of mutated.
func (s *Service) authorizeStoredPath(path string) error {
	resolved, err := s.resolve(path)
	if err != nil {
		return err
	}
	if resolved != path {
		return fmt.Errorf("%w: %q now resolves to %q", ErrPathChanged, path, resolved)
	}
	return nil
}

// resolveExistingDirectory canonicalizes input and additionally requires it to
// be an existing directory.
func (s *Service) resolveExistingDirectory(input string) (string, error) {
	resolved, err := s.resolve(input)
	if err != nil {
		return "", err
	}
	if err := s.requireDirectory(resolved); err != nil {
		return "", err
	}
	return resolved, nil
}

// requireDirectory fails unless path exists and is a directory.
func (s *Service) requireDirectory(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %q", ErrDirectoryMissing, path)
		}
		return fmt.Errorf("projects: inspect %q: %w", path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %q", ErrNotDirectory, path)
	}
	return nil
}

// validateName rejects names that are empty, reserved, or would name a path
// other than a single direct child directory.
func validateName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("%w: name is empty", ErrInvalidName)
	case name == "." || name == "..":
		return fmt.Errorf("%w: %q is reserved", ErrInvalidName, name)
	case strings.ContainsAny(name, `/\`):
		return fmt.Errorf("%w: %q contains a path separator", ErrInvalidName, name)
	case strings.ContainsRune(name, 0):
		return fmt.Errorf("%w: %q contains a NUL byte", ErrInvalidName, name)
	default:
		return nil
	}
}

// confirmNameMatches requires the caller to have typed the project's current
// name before a destructive or relocating operation.
func confirmNameMatches(row Project, confirmName string) error {
	if confirmName != row.Name {
		return fmt.Errorf("%w: want %q", ErrConfirmationMismatch, row.Name)
	}
	return nil
}

// pathWithin reports whether child lies strictly inside parent. Segments
// compare through the platform path policy, so Windows case-insensitivity
// applies without a GOOS branch; both sides arrive canonical and absolute
// from paths.Resolve.
func pathWithin(parent, child string) bool {
	dirs := platform.New().Dirs()
	parentSegs := strings.Split(filepath.Clean(parent), string(filepath.Separator))
	childSegs := strings.Split(filepath.Clean(child), string(filepath.Separator))
	if len(childSegs) <= len(parentSegs) {
		return false
	}
	for i, seg := range parentSegs {
		if !dirs.SamePath(seg, childSegs[i]) {
			return false
		}
	}
	return true
}

const previewTicketTTL = 10 * time.Minute

// CreatePreviewTicket generates a 32-byte cryptographic random ticket for previewing project files.
// A non-zero worktreeID scopes the ticket to that worktree's directory.
func (s *Service) CreatePreviewTicket(ctx context.Context, projectID uint, worktreeID ...uint) (string, error) {
	if _, err := s.repo.Get(projectID); err != nil {
		return "", err
	}
	scope := uint(0)
	if len(worktreeID) > 0 {
		scope = worktreeID[0]
	}
	if scope != 0 {
		if _, err := s.repo.GetWorktree(projectID, scope); err != nil {
			return "", err
		}
	}

	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("failed to generate preview ticket: %w", err)
	}
	ticket := hex.EncodeToString(b)

	s.previewMu.Lock()
	defer s.previewMu.Unlock()

	now := time.Now()
	for k, v := range s.previewTickets {
		if now.After(v.expiresAt) {
			delete(s.previewTickets, k)
		}
	}

	s.previewTickets[ticket] = previewTicketInfo{
		projectID:  projectID,
		worktreeID: scope,
		expiresAt:  now.Add(previewTicketTTL),
	}

	return ticket, nil
}

// ValidatePreviewTicket checks whether a ticket is valid, unexpired, and matches the given project ID.
func (s *Service) ValidatePreviewTicket(ticket string, projectID uint) bool {
	_, ok := s.PreviewTicketScope(ticket, projectID)
	return ok
}

// PreviewTicketScope returns the worktree scope of a valid ticket. A zero
// worktree id means the project's main working directory.
func (s *Service) PreviewTicketScope(ticket string, projectID uint) (uint, bool) {
	if ticket == "" {
		return 0, false
	}
	s.previewMu.RLock()
	defer s.previewMu.RUnlock()

	info, ok := s.previewTickets[ticket]
	if !ok {
		return 0, false
	}
	if info.projectID != projectID {
		return 0, false
	}
	if time.Now().After(info.expiresAt) {
		return 0, false
	}
	return info.worktreeID, true
}
