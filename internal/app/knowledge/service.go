package knowledge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"devplatform/internal/app/paths"
	"devplatform/internal/app/projects"
	"devplatform/internal/core/agents"
)

// SystemProjectEnsurer creates or retrieves the hidden platform-managed project
// that backs the knowledge workspace directory (<dataDir>/knowledge/).
type SystemProjectEnsurer interface {
	EnsureSystemProject(systemKey, name, dir string) (projects.Project, error)
}

// Service manages knowledge bases, local Markdown documents, AGENTS.md sync,
// and the hidden organizer workspace project.
type Service struct {
	repo             Repository
	rootDir          string
	projectEnsurer   SystemProjectEnsurer
	organizerBackend agents.BackendID
	now              func() time.Time

	mu                 sync.RWMutex
	organizerProjectID uint
	changeListeners    []DocumentChangeListener
}

// Option customizes a knowledge Service.
type Option func(*Service)

// WithProjectEnsurer wires the project service used to register the hidden
// <dataDir>/knowledge/ system project.
func WithProjectEnsurer(ensurer SystemProjectEnsurer) Option {
	return func(s *Service) {
		s.projectEnsurer = ensurer
	}
}

// WithOrganizerBackend injects the fixed agent backend identifier from the
// composition root so the generic app layer never names a concrete backend.
func WithOrganizerBackend(backend agents.BackendID) Option {
	return func(s *Service) {
		s.organizerBackend = backend
	}
}

// OnDocumentChanged registers a listener for future indexing/retrieval extensions.
func (s *Service) OnDocumentChanged(listener DocumentChangeListener) {
	if listener == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changeListeners = append(s.changeListeners, listener)
}

func (s *Service) emitChanged(ev DocumentChangedEvent) {
	s.mu.RLock()
	listeners := append([]DocumentChangeListener(nil), s.changeListeners...)
	s.mu.RUnlock()
	for _, fn := range listeners {
		fn(ev)
	}
}

// NewService constructs a knowledge Service rooted at <dataDir>/knowledge.
func NewService(repo Repository, dataDir string, opts ...Option) *Service {
	rawRoot := filepath.Join(strings.TrimSpace(dataDir), "knowledge")
	if resolved, err := paths.Resolve(rawRoot); err == nil {
		rawRoot = resolved
	} else {
		rawRoot = filepath.Clean(rawRoot)
	}
	s := &Service{
		repo:    repo,
		rootDir: rawRoot,
		now:     func() time.Time { return time.Now() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// Bootstrap idempotently initializes <dataDir>/knowledge/, the built-in inbox,
// the hidden system project record, and <dataDir>/knowledge/AGENTS.md.
func (s *Service) Bootstrap() error {
	if err := os.MkdirAll(s.rootDir, 0o755); err != nil {
		return fmt.Errorf("knowledge: create root dir %q: %w", s.rootDir, err)
	}
	if resolved, err := paths.Resolve(s.rootDir); err == nil {
		s.rootDir = resolved
	}

	if _, err := s.repo.EnsureInbox(InboxSlug, InboxName, DefaultInboxDescription); err != nil {
		return err
	}

	bases, err := s.repo.List()
	if err != nil {
		return err
	}
	for _, kb := range bases {
		kbDir, err := s.resolveKBDir(kb.Slug)
		if err != nil {
			continue
		}
		if err := os.MkdirAll(kbDir, 0o755); err != nil {
			return fmt.Errorf("knowledge: ensure dir for %q: %w", kb.Slug, err)
		}
	}

	if s.projectEnsurer != nil {
		proj, err := s.projectEnsurer.EnsureSystemProject(SystemProjectKey, SystemProjectName, s.rootDir)
		if err != nil {
			return fmt.Errorf("knowledge: ensure system project: %w", err)
		}
		s.mu.Lock()
		s.organizerProjectID = proj.ID
		s.mu.Unlock()
	}

	return s.SyncAgentsMD()
}

// Workspace returns the organizer project ID, fixed organizer backend ID, and root path.
func (s *Service) Workspace() WorkspaceInfo {
	s.mu.RLock()
	projID := s.organizerProjectID
	s.mu.RUnlock()
	return WorkspaceInfo{
		OrganizerProjectID: projID,
		OrganizerBackend:   string(s.organizerBackend),
		RootPath:           s.rootDir,
	}
}

// ListBases returns all knowledge bases (inbox pinned first) with live doc counts.
func (s *Service) ListBases() ([]KnowledgeBase, error) {
	bases, err := s.repo.List()
	if err != nil {
		return nil, err
	}
	for i := range bases {
		if kbDir, err := s.resolveKBDir(bases[i].Slug); err == nil {
			bases[i].DocCount = countMarkdownFiles(kbDir)
		}
	}
	return bases, nil
}

// CreateBase registers a new custom knowledge base, creates its directory, and syncs AGENTS.md.
func (s *Service) CreateBase(input CreateBaseInput) (KnowledgeBase, error) {
	slug, err := validateSlug(input.Slug)
	if err != nil {
		return KnowledgeBase{}, err
	}
	if slug == InboxSlug {
		return KnowledgeBase{}, ErrBaseExists
	}
	name, err := validateBaseName(input.Name)
	if err != nil {
		return KnowledgeBase{}, err
	}
	desc := strings.TrimSpace(input.Description)

	if _, err := s.repo.GetBySlug(slug); err == nil {
		return KnowledgeBase{}, ErrBaseExists
	} else if !errors.Is(err, ErrBaseNotFound) {
		return KnowledgeBase{}, err
	}

	kbDir, err := s.resolveKBDir(slug)
	if err != nil {
		return KnowledgeBase{}, err
	}
	if err := os.MkdirAll(kbDir, 0o755); err != nil {
		return KnowledgeBase{}, fmt.Errorf("knowledge: create base dir %q: %w", kbDir, err)
	}

	created, err := s.repo.Create(KnowledgeBase{
		Slug:        slug,
		Name:        name,
		Description: desc,
	})
	if err != nil {
		return KnowledgeBase{}, err
	}
	created.DocCount = countMarkdownFiles(kbDir)
	if err := s.SyncAgentsMD(); err != nil {
		return KnowledgeBase{}, err
	}
	return created, nil
}

// UpdateBase updates a custom knowledge base's name and description and syncs AGENTS.md.
func (s *Service) UpdateBase(slug string, input UpdateBaseInput) (KnowledgeBase, error) {
	validSlug, err := validateSlug(slug)
	if err != nil {
		return KnowledgeBase{}, err
	}
	existing, err := s.repo.GetBySlug(validSlug)
	if err != nil {
		return KnowledgeBase{}, err
	}
	if existing.IsInbox || validSlug == InboxSlug {
		return KnowledgeBase{}, ErrInboxProtected
	}
	name, err := validateBaseName(input.Name)
	if err != nil {
		return KnowledgeBase{}, err
	}
	desc := strings.TrimSpace(input.Description)

	updated, err := s.repo.Update(validSlug, name, desc)
	if err != nil {
		return KnowledgeBase{}, err
	}
	if kbDir, err := s.resolveKBDir(validSlug); err == nil {
		updated.DocCount = countMarkdownFiles(kbDir)
	}
	if err := s.SyncAgentsMD(); err != nil {
		return KnowledgeBase{}, err
	}
	return updated, nil
}

// DeleteBase removes a custom knowledge base record and its backing directory, then syncs AGENTS.md.
func (s *Service) DeleteBase(slug string) error {
	validSlug, err := validateSlug(slug)
	if err != nil {
		return err
	}
	if validSlug == InboxSlug {
		return ErrInboxProtected
	}
	existing, err := s.repo.GetBySlug(validSlug)
	if err != nil {
		return err
	}
	if existing.IsInbox {
		return ErrInboxProtected
	}
	kbDir, err := s.resolveKBDir(validSlug)
	if err != nil {
		return err
	}
	if err := s.repo.DeleteBySlug(validSlug); err != nil {
		return err
	}
	if err := os.RemoveAll(kbDir); err != nil {
		return fmt.Errorf("knowledge: remove base dir %q: %w", kbDir, err)
	}
	return s.SyncAgentsMD()
}

// Tree scans the disk directory of slug and returns the folder/.md tree.
func (s *Service) Tree(slug string) (TreeResponse, error) {
	validSlug, err := validateSlug(slug)
	if err != nil {
		return TreeResponse{}, err
	}
	if _, err := s.repo.GetBySlug(validSlug); err != nil {
		return TreeResponse{}, err
	}
	kbDir, err := s.resolveKBDir(validSlug)
	if err != nil {
		return TreeResponse{}, err
	}
	nodes, docCount, err := scanTreeDir(kbDir, "")
	if err != nil {
		return TreeResponse{}, err
	}
	return TreeResponse{
		KBSlug:   validSlug,
		DocCount: docCount,
		Nodes:    nodes,
	}, nil
}

// ReadDoc reads a single Markdown document and parses its Frontmatter.
func (s *Service) ReadDoc(slug, relPath string) (DocumentDetail, error) {
	validSlug, err := validateSlug(slug)
	if err != nil {
		return DocumentDetail{}, err
	}
	if _, err := s.repo.GetBySlug(validSlug); err != nil {
		return DocumentDetail{}, err
	}
	cleanRel, err := cleanRelPath(relPath, false)
	if err != nil {
		return DocumentDetail{}, err
	}
	if !isAllowedExt(cleanRel) {
		return DocumentDetail{}, ErrInvalidExt
	}
	kbDir, err := s.resolveKBDir(validSlug)
	if err != nil {
		return DocumentDetail{}, err
	}
	fullPath, err := resolveWithinDir(kbDir, cleanRel)
	if err != nil {
		return DocumentDetail{}, err
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DocumentDetail{}, ErrNodeNotFound
		}
		return DocumentDetail{}, fmt.Errorf("knowledge: stat %q: %w", cleanRel, err)
	}
	if info.IsDir() {
		return DocumentDetail{}, ErrInvalidPath
	}
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		return DocumentDetail{}, fmt.Errorf("knowledge: read %q: %w", cleanRel, err)
	}
	content := string(raw)
	fm, _ := parseFrontmatter(content)
	return DocumentDetail{
		KBSlug:      validSlug,
		Path:        cleanRel,
		Name:        filepath.Base(cleanRel),
		Content:     content,
		Frontmatter: fm,
		UpdatedAt:   formatDisplayTime(info.ModTime()),
	}, nil
}

// SaveDoc creates or updates a Markdown document atomically on disk.
func (s *Service) SaveDoc(slug string, input SaveDocInput) (DocumentDetail, error) {
	validSlug, err := validateSlug(slug)
	if err != nil {
		return DocumentDetail{}, err
	}
	if _, err := s.repo.GetBySlug(validSlug); err != nil {
		return DocumentDetail{}, err
	}
	cleanRel, err := cleanRelPath(input.Path, false)
	if err != nil {
		return DocumentDetail{}, err
	}
	if !isAllowedExt(cleanRel) {
		return DocumentDetail{}, ErrInvalidExt
	}
	kbDir, err := s.resolveKBDir(validSlug)
	if err != nil {
		return DocumentDetail{}, err
	}
	fullPath, err := resolveWithinDir(kbDir, cleanRel)
	if err != nil {
		return DocumentDetail{}, err
	}
	if info, err := os.Stat(fullPath); err == nil {
		if info.IsDir() {
			return DocumentDetail{}, ErrNodeExists
		}
		if input.CreateOnly {
			return DocumentDetail{}, ErrNodeExists
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return DocumentDetail{}, fmt.Errorf("knowledge: inspect %q: %w", cleanRel, err)
	}

	if err := writeFileAtomic(fullPath, []byte(input.Content)); err != nil {
		return DocumentDetail{}, err
	}
	info, err := os.Stat(fullPath)
	updatedAt := formatDisplayTime(s.now())
	if err == nil {
		updatedAt = formatDisplayTime(info.ModTime())
	}
	fm, _ := parseFrontmatter(input.Content)
	s.emitChanged(DocumentChangedEvent{
		Kind:    DocumentSaved,
		KBSlug:  validSlug,
		RelPath: cleanRel,
	})
	return DocumentDetail{
		KBSlug:      validSlug,
		Path:        cleanRel,
		Name:        filepath.Base(cleanRel),
		Content:     input.Content,
		Frontmatter: fm,
		UpdatedAt:   updatedAt,
	}, nil
}

// CreateDir creates a subdirectory inside a knowledge base.
func (s *Service) CreateDir(slug, relPath string) (TreeNode, error) {
	validSlug, err := validateSlug(slug)
	if err != nil {
		return TreeNode{}, err
	}
	if _, err := s.repo.GetBySlug(validSlug); err != nil {
		return TreeNode{}, err
	}
	cleanRel, err := cleanRelPath(relPath, false)
	if err != nil {
		return TreeNode{}, err
	}
	kbDir, err := s.resolveKBDir(validSlug)
	if err != nil {
		return TreeNode{}, err
	}
	fullPath, err := resolveWithinDir(kbDir, cleanRel)
	if err != nil {
		return TreeNode{}, err
	}
	if _, err := os.Stat(fullPath); err == nil {
		return TreeNode{}, ErrNodeExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return TreeNode{}, fmt.Errorf("knowledge: inspect dir %q: %w", cleanRel, err)
	}
	if err := os.MkdirAll(fullPath, 0o755); err != nil {
		return TreeNode{}, fmt.Errorf("knowledge: create dir %q: %w", cleanRel, err)
	}
	return TreeNode{
		Type: "folder",
		Name: filepath.Base(cleanRel),
		Path: cleanRel,
	}, nil
}

// RenameNode renames a file or directory within the same knowledge base.
func (s *Service) RenameNode(input RenameNodeInput) (RenameNodeResult, error) {
	validSlug, err := validateSlug(input.KBSlug)
	if err != nil {
		return RenameNodeResult{}, err
	}
	if _, err := s.repo.GetBySlug(validSlug); err != nil {
		return RenameNodeResult{}, err
	}
	oldRel, err := cleanRelPath(input.OldPath, false)
	if err != nil {
		return RenameNodeResult{}, err
	}
	newName, err := validateNodeName(input.NewName)
	if err != nil {
		return RenameNodeResult{}, err
	}

	kbDir, err := s.resolveKBDir(validSlug)
	if err != nil {
		return RenameNodeResult{}, err
	}
	oldFull, err := resolveWithinDir(kbDir, oldRel)
	if err != nil {
		return RenameNodeResult{}, err
	}
	info, err := os.Stat(oldFull)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RenameNodeResult{}, ErrNodeNotFound
		}
		return RenameNodeResult{}, fmt.Errorf("knowledge: stat %q: %w", oldRel, err)
	}
	nodeType := "file"
	if info.IsDir() {
		nodeType = "folder"
	} else if !isAllowedExt(newName) {
		return RenameNodeResult{}, ErrInvalidExt
	}

	parentRel := filepath.ToSlash(filepath.Dir(filepath.FromSlash(oldRel)))
	newRel := newName
	if parentRel != "." && parentRel != "" {
		newRel = parentRel + "/" + newName
	}
	if newRel == oldRel {
		return RenameNodeResult{
			KBSlug:  validSlug,
			OldPath: oldRel,
			NewPath: newRel,
			Name:    newName,
			Type:    nodeType,
		}, nil
	}

	newFull, err := resolveWithinDir(kbDir, newRel)
	if err != nil {
		return RenameNodeResult{}, err
	}
	if _, err := os.Stat(newFull); err == nil {
		return RenameNodeResult{}, ErrNodeExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return RenameNodeResult{}, fmt.Errorf("knowledge: inspect target %q: %w", newRel, err)
	}
	if err := os.Rename(oldFull, newFull); err != nil {
		return RenameNodeResult{}, fmt.Errorf("knowledge: rename %q -> %q: %w", oldRel, newRel, err)
	}

	if nodeType == "file" {
		s.emitChanged(DocumentChangedEvent{
			Kind:        DocumentRenamed,
			KBSlug:      validSlug,
			RelPath:     newRel,
			PrevKBSlug:  validSlug,
			PrevRelPath: oldRel,
		})
	}
	return RenameNodeResult{
		KBSlug:  validSlug,
		OldPath: oldRel,
		NewPath: newRel,
		Name:    newName,
		Type:    nodeType,
	}, nil
}

// MoveNode moves a file or folder within or across knowledge bases.
func (s *Service) MoveNode(input MoveNodeInput) (MoveNodeResult, error) {
	srcSlug, err := validateSlug(input.SourceKBSlug)
	if err != nil {
		return MoveNodeResult{}, err
	}
	dstSlug, err := validateSlug(input.TargetKBSlug)
	if err != nil {
		return MoveNodeResult{}, err
	}
	if _, err := s.repo.GetBySlug(srcSlug); err != nil {
		return MoveNodeResult{}, err
	}
	if _, err := s.repo.GetBySlug(dstSlug); err != nil {
		return MoveNodeResult{}, err
	}

	srcRel, err := cleanRelPath(input.SourcePath, false)
	if err != nil {
		return MoveNodeResult{}, err
	}
	targetDirRel, err := cleanRelPath(input.TargetDir, true)
	if err != nil {
		return MoveNodeResult{}, err
	}

	srcKBDir, err := s.resolveKBDir(srcSlug)
	if err != nil {
		return MoveNodeResult{}, err
	}
	dstKBDir, err := s.resolveKBDir(dstSlug)
	if err != nil {
		return MoveNodeResult{}, err
	}

	srcFull, err := resolveWithinDir(srcKBDir, srcRel)
	if err != nil {
		return MoveNodeResult{}, err
	}
	info, err := os.Stat(srcFull)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return MoveNodeResult{}, ErrNodeNotFound
		}
		return MoveNodeResult{}, fmt.Errorf("knowledge: stat %q: %w", srcRel, err)
	}

	nodeName := filepath.Base(srcRel)
	if strings.TrimSpace(input.NewName) != "" {
		nodeName, err = validateNodeName(input.NewName)
		if err != nil {
			return MoveNodeResult{}, err
		}
	}
	nodeType := "file"
	if info.IsDir() {
		nodeType = "folder"
	} else if !isAllowedExt(nodeName) {
		return MoveNodeResult{}, ErrInvalidExt
	}

	dstDirFull, err := resolveWithinDir(dstKBDir, targetDirRel)
	if err != nil {
		return MoveNodeResult{}, err
	}
	if err := os.MkdirAll(dstDirFull, 0o755); err != nil {
		return MoveNodeResult{}, fmt.Errorf("knowledge: ensure target dir: %w", err)
	}

	dstRel := nodeName
	if targetDirRel != "" {
		dstRel = targetDirRel + "/" + nodeName
	}
	dstFull, err := resolveWithinDir(dstKBDir, dstRel)
	if err != nil {
		return MoveNodeResult{}, err
	}

	if info.IsDir() && sameOrChildPath(srcFull, dstFull) {
		return MoveNodeResult{}, ErrInvalidTarget
	}
	if srcFull == dstFull {
		return MoveNodeResult{
			SourceKBSlug: srcSlug,
			SourcePath:   srcRel,
			TargetKBSlug: dstSlug,
			TargetPath:   dstRel,
			Name:         nodeName,
			Type:         nodeType,
		}, nil
	}
	if _, err := os.Stat(dstFull); err == nil {
		return MoveNodeResult{}, ErrNodeExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return MoveNodeResult{}, fmt.Errorf("knowledge: inspect target %q: %w", dstRel, err)
	}

	if err := os.Rename(srcFull, dstFull); err != nil {
		return MoveNodeResult{}, fmt.Errorf("knowledge: move %q -> %q: %w", srcRel, dstRel, err)
	}

	if nodeType == "file" {
		s.emitChanged(DocumentChangedEvent{
			Kind:        DocumentMoved,
			KBSlug:      dstSlug,
			RelPath:     dstRel,
			PrevKBSlug:  srcSlug,
			PrevRelPath: srcRel,
		})
	}
	return MoveNodeResult{
		SourceKBSlug: srcSlug,
		SourcePath:   srcRel,
		TargetKBSlug: dstSlug,
		TargetPath:   dstRel,
		Name:         nodeName,
		Type:         nodeType,
	}, nil
}

// DeleteNode removes a file or directory inside a knowledge base (root is protected).
func (s *Service) DeleteNode(slug, relPath string) error {
	validSlug, err := validateSlug(slug)
	if err != nil {
		return err
	}
	if _, err := s.repo.GetBySlug(validSlug); err != nil {
		return err
	}
	if strings.TrimSpace(relPath) == "" || strings.TrimSpace(relPath) == "." || strings.TrimSpace(relPath) == "/" {
		return ErrRootProtected
	}
	cleanRel, err := cleanRelPath(relPath, false)
	if err != nil {
		return err
	}
	kbDir, err := s.resolveKBDir(validSlug)
	if err != nil {
		return err
	}
	fullPath, err := resolveWithinDir(kbDir, cleanRel)
	if err != nil {
		return err
	}
	if fullPath == kbDir {
		return ErrRootProtected
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNodeNotFound
		}
		return fmt.Errorf("knowledge: stat %q: %w", cleanRel, err)
	}
	if info.IsDir() {
		if err := os.RemoveAll(fullPath); err != nil {
			return fmt.Errorf("knowledge: remove dir %q: %w", cleanRel, err)
		}
		return nil
	}
	if err := os.Remove(fullPath); err != nil {
		return fmt.Errorf("knowledge: remove file %q: %w", cleanRel, err)
	}
	s.emitChanged(DocumentChangedEvent{
		Kind:    DocumentDeleted,
		KBSlug:  validSlug,
		RelPath: cleanRel,
	})
	return nil
}

// SaveToInbox writes a Markdown report into <dataDir>/knowledge/inbox/ with
// YYYY-MM-DD-<safe-slug>.md naming and YAML frontmatter.
func (s *Service) SaveToInbox(input SaveToInboxInput) (SaveToInboxResult, error) {
	title := strings.TrimSpace(input.Title)
	if title == "" {
		return SaveToInboxResult{}, fmt.Errorf("%w: title is required", ErrInvalidName)
	}
	if strings.TrimSpace(input.Content) == "" {
		return SaveToInboxResult{}, fmt.Errorf("%w: content is required", ErrInvalidPath)
	}

	if _, err := s.repo.EnsureInbox(InboxSlug, InboxName, DefaultInboxDescription); err != nil {
		return SaveToInboxResult{}, err
	}
	inboxDir, err := s.resolveKBDir(InboxSlug)
	if err != nil {
		return SaveToInboxResult{}, err
	}
	if err := os.MkdirAll(inboxDir, 0o755); err != nil {
		return SaveToInboxResult{}, fmt.Errorf("knowledge: ensure inbox dir: %w", err)
	}

	now := s.now()
	datePrefix := now.Local().Format("2006-01-02")
	rawBase := strings.TrimSpace(input.Filename)
	rawBase = strings.TrimSuffix(rawBase, ".md")
	rawBase = strings.TrimSuffix(rawBase, ".MD")
	if rawBase == "" {
		rawBase = title
	}
	slugPart := buildSafeSlug(rawBase)
	stem := datePrefix + "-" + slugPart
	if len(rawBase) >= 11 && rawBase[4] == '-' && rawBase[7] == '-' && rawBase[10] == '-' {
		// Preserve caller-provided date prefix when present.
		stem = slugPart
	}

	mergedContent, err := mergeInboxContent(input, now)
	if err != nil {
		return SaveToInboxResult{}, fmt.Errorf("knowledge: format frontmatter: %w", err)
	}

	var chosenName string
	var chosenPath string
	for attempt := 1; attempt <= 999; attempt++ {
		name := stem + ".md"
		if attempt > 1 {
			name = fmt.Sprintf("%s-%d.md", stem, attempt)
		}
		candidate, err := resolveWithinDir(inboxDir, name)
		if err != nil {
			return SaveToInboxResult{}, err
		}
		if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			chosenName = name
			chosenPath = candidate
			break
		}
	}
	if chosenPath == "" {
		return SaveToInboxResult{}, ErrNodeExists
	}

	if err := writeFileAtomic(chosenPath, []byte(mergedContent)); err != nil {
		return SaveToInboxResult{}, err
	}
	s.emitChanged(DocumentChangedEvent{
		Kind:    DocumentSaved,
		KBSlug:  InboxSlug,
		RelPath: chosenName,
	})
	return SaveToInboxResult{
		KBSlug:   InboxSlug,
		Filename: chosenName,
		Path:     chosenPath,
	}, nil
}
