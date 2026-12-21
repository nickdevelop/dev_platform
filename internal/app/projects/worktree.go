package projects

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"devplatform/internal/app/paths"
	"devplatform/internal/core/platform"
)

// Worktree errors. Handlers map them to stable HTTP error codes.
var (
	// ErrWorktreeNotFound reports an operation on a worktree that is not
	// registered for the given project.
	ErrWorktreeNotFound = errors.New("projects: worktree not found")
	// ErrWorktreeExists reports that the requested branch or directory is
	// already registered as a worktree.
	ErrWorktreeExists = errors.New("projects: worktree already exists")
	// ErrWorktreeDirty reports that a worktree still has uncommitted or
	// untracked changes, so removing it would discard work.
	ErrWorktreeDirty = errors.New("projects: worktree has uncommitted changes")
	// ErrInvalidCommitRef reports that a commit reference is malformed or invalid.
	ErrInvalidCommitRef = errors.New("projects: invalid commit reference")
	// ErrCommitNotFound reports that the requested commit was not found in the repository.
	ErrCommitNotFound = errors.New("projects: commit not found")
	// ErrBranchNotFound reports that the requested local branch does not exist.
	ErrBranchNotFound = errors.New("projects: branch not found")
	// ErrBranchCheckedOut reports that the requested branch is already checked out
	// in the main checkout or another worktree.
	ErrBranchCheckedOut = errors.New("projects: branch is already checked out")
	// ErrInvalidWorktreeMode reports an unrecognized worktree creation mode.
	ErrInvalidWorktreeMode = errors.New("projects: invalid worktree mode")
)

const (
	// WorktreeCreateModeNew creates a new branch when adding a worktree.
	WorktreeCreateModeNew = "new"
	// WorktreeCreateModeExisting checks out an existing local branch in a new worktree.
	WorktreeCreateModeExisting = "existing"
)

// BranchCheckoutOwner describes where a local branch is currently checked out.
type BranchCheckoutOwner struct {
	Branch     string `json:"branch"`
	Path       string `json:"path"`
	Kind       string `json:"kind"` // "main" | "managed" | "external"
	WorktreeID uint   `json:"worktreeId,omitempty"`
}

// RemoveWorktreeResult reports the outcome of removing a worktree, including
// whether an optional safe branch deletion succeeded.
type RemoveWorktreeResult struct {
	Removed       bool   `json:"removed"`
	Branch        string `json:"branch"`
	BranchDeleted bool   `json:"branchDeleted"`
	BranchError   string `json:"branchError,omitempty"`
	BranchMessage string `json:"branchMessage,omitempty"`
}

// Worktree is the JSON-stable representation of one platform-managed git
// worktree. Available is computed when listing: a worktree whose directory was
// deleted outside the platform stays visible with Available false.
type Worktree struct {
	ID         uint      `json:"id"`
	ProjectID  uint      `json:"projectId"`
	Path       string    `json:"path"`
	Branch     string    `json:"branch"`
	BaseBranch string    `json:"baseBranch,omitempty"`
	Available  bool      `json:"available"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// CreateWorktreeInput is the validated request for creating one worktree.
type CreateWorktreeInput struct {
	// Mode selects "new" (default, creates a new branch) or "existing" (checks
	// out an existing local branch without creating a new one).
	Mode string `json:"mode,omitempty"`
	// Branch is the new branch (mode="new") or existing local branch
	// (mode="existing") checked out in the worktree.
	// When empty in mode="new" and Commit is provided, defaults to wt-<short-commit>.
	Branch string `json:"branch"`
	// BaseBranch is the branch the new branch starts from. Empty means HEAD.
	// Ignored in mode="existing".
	BaseBranch string `json:"baseBranch,omitempty"`
	// Commit is an explicit commit ID or ref to create the worktree from.
	// Takes precedence over BaseBranch when provided. Ignored in mode="existing".
	Commit string `json:"commit,omitempty"`
	// Path optionally overrides the default sibling directory. Empty means
	// <project parent>/<repo>-worktrees/<branch slug>.
	Path string `json:"path,omitempty"`
}

// worktreeSlugAscii is the branch shape whose directory name is derived exactly
// as it always was, so enabling Unicode branches migrates no existing worktree.
var worktreeSlugAscii = regexp.MustCompile(`^[a-zA-Z0-9._/-]+$`)

var worktreeSlugUnsafe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// worktreeSlugKeep is the rune set a directory name may carry verbatim: letters
// and digits of any script plus `.` `_` `-`. Everything else, `/` included,
// becomes the separator.
func worktreeSlugKeep(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '-'
}

// ListWorktrees returns the project's registered worktrees in creation order.
// Availability is probed here rather than stored, so a directory removed
// outside the platform is reported honestly.
func (s *Service) ListWorktrees(ctx context.Context, projectID uint) ([]Worktree, error) {
	if _, err := s.load(projectID); err != nil {
		return nil, err
	}
	list, err := s.repo.ListWorktrees(projectID)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Available = directoryExists(list[i].Path)
	}
	return list, nil
}

// listCheckedOutBranches parses `git worktree list --porcelain` and classifies
// each checked-out local branch as owned by the main checkout, a platform-managed
// worktree, or an external worktree.
func (s *Service) listCheckedOutBranches(ctx context.Context, projectRoot string, projectID uint) (map[string]BranchCheckoutOwner, error) {
	out, err := gitRun(ctx, projectRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	managed, _ := s.repo.ListWorktrees(projectID)
	dirs := platform.New().Dirs()

	owners := make(map[string]BranchCheckoutOwner)
	var curPath string
	var curBranch string
	flush := func() {
		if curPath == "" || curBranch == "" {
			curPath = ""
			curBranch = ""
			return
		}
		owner := BranchCheckoutOwner{
			Branch: curBranch,
			Path:   curPath,
			Kind:   "external",
		}
		if dirs.SamePath(curPath, projectRoot) {
			owner.Kind = "main"
		} else {
			for _, wt := range managed {
				if dirs.SamePath(curPath, wt.Path) {
					owner.Kind = "managed"
					owner.WorktreeID = wt.ID
					break
				}
			}
		}
		owners[curBranch] = owner
		curPath = ""
		curBranch = ""
	}

	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, "worktree ") {
			flush()
			curPath = strings.TrimSpace(strings.TrimPrefix(line, "worktree "))
		} else if strings.HasPrefix(line, "branch ") {
			ref := strings.TrimSpace(strings.TrimPrefix(line, "branch "))
			if strings.HasPrefix(ref, "refs/heads/") {
				curBranch = strings.TrimPrefix(ref, "refs/heads/")
			}
		}
	}
	flush()
	return owners, nil
}

// CreateWorktree creates a git worktree for the project. By default (mode="new")
// it creates a new branch; with mode="existing" it checks out an existing local
// branch that is not already checked out in another worktree.
// The project must be the root of a git work tree. The directory is created by
// git; an existing target is never reused or overwritten.
func (s *Service) CreateWorktree(ctx context.Context, projectID uint, input CreateWorktreeInput) (Worktree, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row, err := s.load(projectID)
	if err != nil {
		return Worktree{}, err
	}
	if err := s.requireGitRoot(ctx, row.Path); err != nil {
		return Worktree{}, err
	}

	mode := strings.TrimSpace(input.Mode)
	if mode == "" {
		mode = WorktreeCreateModeNew
	}
	if mode != WorktreeCreateModeNew && mode != WorktreeCreateModeExisting {
		return Worktree{}, ErrInvalidWorktreeMode
	}

	if mode == WorktreeCreateModeExisting {
		return s.createWorktreeExistingBranch(ctx, row, input)
	}

	var startPoint string
	var recordBase string

	commitInput := strings.TrimSpace(input.Commit)
	baseBranchInput := strings.TrimSpace(input.BaseBranch)

	if commitInput != "" {
		if !isValidCommitRef(commitInput) {
			return Worktree{}, ErrInvalidCommitRef
		}
		fullHash, err := gitOutput(ctx, row.Path, "rev-parse", "--verify", commitInput+"^{commit}")
		if err != nil || fullHash == "" {
			return Worktree{}, fmt.Errorf("%w: %q", ErrCommitNotFound, commitInput)
		}
		shortHash, err := gitOutput(ctx, row.Path, "rev-parse", "--short", fullHash)
		if err != nil || shortHash == "" {
			shortHash = fullHash
			if len(shortHash) > 7 {
				shortHash = shortHash[:7]
			}
		}
		startPoint = fullHash
		recordBase = shortHash
	} else if baseBranchInput != "" {
		if isValidCommitRef(baseBranchInput) {
			if fullHash, err := gitOutput(ctx, row.Path, "rev-parse", "--verify", baseBranchInput+"^{commit}"); err == nil && fullHash != "" {
				isBranch := false
				if localBranches, err := s.ListBranches(ctx, projectID); err == nil && localBranches != nil {
					for _, b := range localBranches.Branches {
						if b == baseBranchInput {
							isBranch = true
							break
						}
					}
				}
				if !isBranch {
					shortHash, err := gitOutput(ctx, row.Path, "rev-parse", "--short", fullHash)
					if err != nil || shortHash == "" {
						shortHash = fullHash
						if len(shortHash) > 7 {
							shortHash = shortHash[:7]
						}
					}
					startPoint = fullHash
					recordBase = shortHash
				}
			}
		}
		if startPoint == "" {
			// The base may itself be a Unicode branch already in the repository,
			// so it is judged by the same rule as the new branch.
			if baseBranchInput != "HEAD" && !validateBranchName(baseBranchInput) {
				return Worktree{}, ErrInvalidBranchName
			}
			startPoint = baseBranchInput
			recordBase = baseBranchInput
		}
	} else {
		currentHead, err := gitOutput(ctx, row.Path, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil || currentHead == "" || currentHead == "HEAD" {
			currentHead = "HEAD"
		}
		startPoint = currentHead
		recordBase = currentHead
	}

	branch := strings.TrimSpace(input.Branch)
	if branch == "" {
		if recordBase != "" && recordBase != "HEAD" {
			candidate := "wt-" + recordBase
			existingList, _ := s.repo.ListWorktrees(projectID)
			usedBranches := make(map[string]bool)
			for _, wt := range existingList {
				usedBranches[wt.Branch] = true
			}
			branch = candidate
			if usedBranches[branch] {
				for i := 1; i <= 100; i++ {
					alt := fmt.Sprintf("%s-%d", candidate, i)
					if !usedBranches[alt] {
						branch = alt
						break
					}
				}
			}
		}
	}
	if !validateBranchName(branch) {
		return Worktree{}, ErrInvalidBranchName
	}

	target, err := s.resolveWorktreeTarget(row, branch, strings.TrimSpace(input.Path))
	if err != nil {
		return Worktree{}, err
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return Worktree{}, fmt.Errorf("projects: create worktree parent for %q: %w", target, err)
	}
	if _, err := os.Lstat(target); err == nil {
		return Worktree{}, fmt.Errorf("%w: %q", ErrWorktreeExists, target)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Worktree{}, fmt.Errorf("projects: inspect worktree target %q: %w", target, err)
	}

	if _, err := gitRun(ctx, row.Path, "worktree", "add", "-b", branch, target, startPoint); err != nil {
		// git may have created the target before failing; it did not exist
		// before this call, so removing it cannot discard user data.
		_ = os.RemoveAll(target)
		return Worktree{}, err
	}

	created, err := s.repo.CreateWorktree(Worktree{
		ProjectID:  projectID,
		Path:       target,
		Branch:     branch,
		BaseBranch: recordBase,
	})
	if err != nil {
		// The record is the platform's source of truth; compensate so a
		// failed insert does not leave an unmanaged worktree behind.
		_, _ = gitRun(ctx, row.Path, "worktree", "remove", "--force", target)
		_, _ = gitRun(ctx, row.Path, "branch", "-D", branch)
		return Worktree{}, err
	}
	created.Available = directoryExists(created.Path)
	return created, nil
}

// createWorktreeExistingBranch checks out an existing local branch in a new
// worktree directory without creating a branch.
func (s *Service) createWorktreeExistingBranch(ctx context.Context, row Project, input CreateWorktreeInput) (Worktree, error) {
	branch := strings.TrimSpace(input.Branch)
	if !validateBranchName(branch) {
		return Worktree{}, ErrInvalidBranchName
	}

	if _, err := gitOutput(ctx, row.Path, "rev-parse", "--verify", "refs/heads/"+branch); err != nil {
		return Worktree{}, fmt.Errorf("%w: %q", ErrBranchNotFound, branch)
	}

	if owners, err := s.listCheckedOutBranches(ctx, row.Path, row.ID); err == nil {
		if owner, taken := owners[branch]; taken {
			return Worktree{}, fmt.Errorf("%w: %s (%s)", ErrBranchCheckedOut, branch, owner.Path)
		}
	}

	target, err := s.resolveWorktreeTarget(row, branch, strings.TrimSpace(input.Path))
	if err != nil {
		return Worktree{}, err
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return Worktree{}, fmt.Errorf("projects: create worktree parent for %q: %w", target, err)
	}
	if _, err := os.Lstat(target); err == nil {
		return Worktree{}, fmt.Errorf("%w: %q", ErrWorktreeExists, target)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Worktree{}, fmt.Errorf("projects: inspect worktree target %q: %w", target, err)
	}

	if _, err := gitRun(ctx, row.Path, "worktree", "add", target, branch); err != nil {
		_ = os.RemoveAll(target)
		return Worktree{}, err
	}

	created, err := s.repo.CreateWorktree(Worktree{
		ProjectID: row.ID,
		Path:      target,
		Branch:    branch,
	})
	if err != nil {
		// Only remove the worktree directory we just created; never delete the
		// caller's pre-existing branch.
		_, _ = gitRun(ctx, row.Path, "worktree", "remove", "--force", target)
		return Worktree{}, err
	}
	created.Available = directoryExists(created.Path)
	return created, nil
}

// RemoveWorktree stops every live instance in the worktree, refuses a dirty
// working tree, removes the directory through git, and finally drops the
// platform record. The branch is deliberately kept.
func (s *Service) RemoveWorktree(ctx context.Context, projectID, worktreeID uint) error {
	_, err := s.RemoveWorktreeWithOptions(ctx, projectID, worktreeID, false)
	return err
}

// RemoveWorktreeWithOptions stops every live instance in the worktree, refuses
// a dirty working tree, removes the directory through git, drops the platform
// record, and optionally attempts a safe `git branch -d` on the branch recorded
// on the worktree. If removing the worktree succeeds but deleting the branch
// fails (e.g. unmerged commits), it returns a partial-success result with err == nil.
func (s *Service) RemoveWorktreeWithOptions(ctx context.Context, projectID, worktreeID uint, deleteBranch bool) (RemoveWorktreeResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row, err := s.load(projectID)
	if err != nil {
		return RemoveWorktreeResult{}, err
	}
	worktree, err := s.repo.GetWorktree(projectID, worktreeID)
	if err != nil {
		return RemoveWorktreeResult{}, err
	}

	pathExists := directoryExists(worktree.Path)
	var actualBranch string
	if pathExists {
		out, statusErr := gitOutputLimit(ctx, worktree.Path, 1<<20, "status", "--porcelain")
		if statusErr != nil {
			return RemoveWorktreeResult{}, statusErr
		}
		if strings.TrimSpace(out) != "" {
			return RemoveWorktreeResult{}, fmt.Errorf("%w: %q", ErrWorktreeDirty, worktree.Path)
		}
		if deleteBranch {
			actualBranch, _ = gitOutput(ctx, worktree.Path, "rev-parse", "--abbrev-ref", "HEAD")
		}
	}

	if s.stopper == nil {
		return RemoveWorktreeResult{}, fmt.Errorf("%w: no instance stopper is configured", ErrInstanceStop)
	}
	if err := s.stopper.StopProjectWorktreeInstances(ctx, projectID, worktreeID); err != nil {
		return RemoveWorktreeResult{}, fmt.Errorf("%w: %v", ErrInstanceStop, err)
	}

	if pathExists {
		if _, err := gitRun(ctx, row.Path, "worktree", "remove", worktree.Path); err != nil {
			return RemoveWorktreeResult{}, err
		}
	} else {
		// The directory is already gone; prune git's stale admin entry.
		_, _ = gitRun(ctx, row.Path, "worktree", "prune")
	}

	if err := s.repo.DeleteWorktree(projectID, worktreeID); err != nil {
		return RemoveWorktreeResult{}, err
	}

	result := RemoveWorktreeResult{
		Removed: true,
		Branch:  worktree.Branch,
	}
	if !deleteBranch {
		return result, nil
	}

	mismatchNote := ""
	if actualBranch != "" && actualBranch != worktree.Branch {
		mismatchNote = fmt.Sprintf("工作树移除前实际处于分支 %s，已按创建时记录的分支 %s 处理。", actualBranch, worktree.Branch)
	}

	if owners, err := s.listCheckedOutBranches(ctx, row.Path, projectID); err == nil {
		if owner, taken := owners[worktree.Branch]; taken {
			result.BranchError = "branch_checked_out"
			msg := fmt.Sprintf("分支 %s 仍在 %s 检出，已保留。", worktree.Branch, owner.Path)
			if mismatchNote != "" {
				msg = mismatchNote + " " + msg
			}
			result.BranchMessage = msg
			return result, nil
		}
	}

	if _, err := gitRun(ctx, row.Path, "branch", "-d", worktree.Branch); err != nil {
		detail := strings.TrimSpace(strings.TrimPrefix(err.Error(), ErrGitOperationFailed.Error()+": "))
		lowerDetail := strings.ToLower(detail)
		if strings.Contains(lowerDetail, "not fully merged") || strings.Contains(detail, "没有完全合并") {
			result.BranchError = "branch_not_merged"
		} else {
			result.BranchError = "branch_delete_failed"
		}
		if detail == "" {
			detail = err.Error()
		}
		if mismatchNote != "" {
			result.BranchMessage = mismatchNote + " " + detail
		} else {
			result.BranchMessage = detail
		}
		return result, nil
	}

	result.BranchDeleted = true
	if mismatchNote != "" {
		result.BranchMessage = mismatchNote
	}
	return result, nil
}

// ResolveWorktreeDirectory returns the canonical working directory of one
// worktree. It is the gate the instance lifecycle uses for worktree-scoped
// sessions: an unknown project/worktree or a missing directory fails rather
// than yielding a directory the platform must not touch.
func (s *Service) ResolveWorktreeDirectory(projectID, worktreeID uint) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.load(projectID); err != nil {
		return "", err
	}
	worktree, err := s.repo.GetWorktree(projectID, worktreeID)
	if err != nil {
		return "", err
	}
	if err := s.authorizeStoredPath(worktree.Path); err != nil {
		return "", err
	}
	if err := s.requireDirectory(worktree.Path); err != nil {
		return "", err
	}
	return worktree.Path, nil
}

// workspaceRoot resolves the filesystem root for a project operation. A zero
// worktree id means the project's main working directory. The worktree lookup
// is always scoped to the project, so cross-project ids cannot be used.
func (s *Service) workspaceRoot(projectID uint, worktreeID ...uint) (string, error) {
	row, err := s.load(projectID)
	if err != nil {
		return "", err
	}
	if len(worktreeID) == 0 || worktreeID[0] == 0 {
		return row.Path, nil
	}
	worktree, err := s.repo.GetWorktree(projectID, worktreeID[0])
	if err != nil {
		return "", err
	}
	if err := s.authorizeStoredPath(worktree.Path); err != nil {
		return "", err
	}
	return worktree.Path, nil
}

// requireGitRoot fails unless directory is the root of a git work tree. A
// project that is merely a subdirectory of a repository is refused with
// ErrNotGitRoot: creating a worktree from it would place the default directory
// inside the repository.
//
// "Is this the root?" is answered by `rev-parse --show-prefix`, which is empty
// exactly when the probed directory is the work tree's top level. Comparing
// `--show-toplevel` against the stored path instead — as this function once did
// — cannot work across platforms: git prints forward slashes on Windows while
// the platform stores the OS-canonical backslash form, and git resolves
// symlinks and mount points to their physical path, so a genuine repository
// root was rejected as not_a_git_repo on every Windows deployment.
func (s *Service) requireGitRoot(ctx context.Context, directory string) error {
	inside, stderr, err := gitOutputLimitErr(ctx, directory, 1024, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(inside) != "true" {
		log.Printf("projects: worktree refused for %q: not a git work tree (stdout=%q stderr=%q err=%v)",
			directory, strings.TrimSpace(inside), stderr, err)
		return ErrNotGitRepo
	}

	prefix, stderr, err := gitOutputLimitErr(ctx, directory, 1024, "rev-parse", "--show-prefix")
	if err != nil {
		log.Printf("projects: worktree refused for %q: rev-parse --show-prefix failed (stderr=%q err=%v)",
			directory, stderr, err)
		return ErrNotGitRepo
	}
	if trimmed := strings.TrimSpace(prefix); trimmed != "" {
		root, _, _ := gitOutputLimitErr(ctx, directory, 1024, "rev-parse", "--show-toplevel")
		log.Printf("projects: worktree refused for %q: %q inside the repository root %q; register the repository root instead",
			directory, trimmed, strings.TrimSpace(root))
		return ErrNotGitRoot
	}
	return nil
}

// resolveWorktreeTarget validates a caller-supplied target or derives the
// default sibling directory. The target must not exist and must not be inside
// the project's own working tree.
func (s *Service) resolveWorktreeTarget(project Project, branch, requested string) (string, error) {
	target := strings.TrimSpace(requested)
	if target == "" {
		target = filepath.Join(
			filepath.Dir(project.Path),
			filepath.Base(project.Path)+"-worktrees",
			worktreeSlug(branch),
		)
	}
	resolved, err := paths.Resolve(target)
	if err != nil {
		return "", err
	}
	if platform.New().Dirs().SamePath(resolved, project.Path) || pathWithin(project.Path, resolved) {
		return "", fmt.Errorf("%w: %q is inside the project", ErrInvalidTarget, resolved)
	}
	if _, err := os.Lstat(resolved); err == nil {
		return "", fmt.Errorf("%w: %q", ErrWorktreeExists, resolved)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("projects: inspect worktree target %q: %w", resolved, err)
	}
	return resolved, nil
}

// worktreeSlug turns a branch name into one safe directory name.
//
// A branch of letters, digits, `._-/` — the shapes in use since this function
// existed — keeps the historical derivation byte for byte, so enabling Unicode
// branches migrates no existing worktree. Anything else is preserved instead of
// flattened: the old rule mapped every CJK character to `-`, which turned
// 测试分支 and 另一分支 into the same directory and reported the second attempt as
// a misleading worktree_exists.
//
// Preserving non-ASCII introduces its own collapse: two names can differ only in
// characters that fold to the same separator, or only in case on a
// case-insensitive filesystem. So every slug that leaves the historical shape
// carries a short hash of the exact branch name, which makes the directory a
// function of the branch and nothing else.
func worktreeSlug(branch string) string {
	if worktreeSlugAscii.MatchString(branch) {
		slug := strings.Trim(worktreeSlugUnsafe.ReplaceAllString(branch, "-"), "-.")
		if slug == "" {
			return "worktree"
		}
		if len(slug) > worktreeSlugBudget {
			slug = strings.Trim(slug[:worktreeSlugBudget], "-.")
			if slug == "" {
				return "worktree"
			}
		}
		return slug
	}

	stem := strings.Map(func(r rune) rune {
		if worktreeSlugKeep(r) {
			return r
		}
		return '-'
	}, branch)
	return decorateSlug(stem, "-"+branchDigest(branch))
}

// worktreeSlugBudget bounds a derived directory name in bytes, matching the limit
// the ASCII path has always enforced.
const worktreeSlugBudget = 120

// branchDigest is the short suffix that keeps two distinct branch names from
// sharing a directory once the readable part has been folded or truncated.
func branchDigest(branch string) string {
	sum := sha256.Sum256([]byte(branch))
	return hex.EncodeToString(sum[:])[:6]
}

// decorateSlug cleans a stem, fits it under the budget next to a mandatory
// suffix, and joins the two.
func decorateSlug(stem, suffix string) string {
	stem = strings.Trim(stem, "-.")
	if stem == "" {
		stem = "worktree"
	}
	if max := worktreeSlugBudget - len(suffix); len(stem) > max {
		stem = strings.Trim(clipToBytes(stem, max), "-.")
		if stem == "" {
			stem = "wt"
		}
	}
	return stem + suffix
}

// clipToBytes returns the longest prefix of s that fits maxBytes without cutting
// a UTF-8 sequence in half — a byte slice of a Chinese branch name would
// otherwise write a directory name ending in a lone continuation byte.
func clipToBytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// directoryExists reports whether path exists and is a directory.
func directoryExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
