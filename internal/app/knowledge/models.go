package knowledge

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// SystemProjectKey identifies the hidden platform-managed project backed by <dataDir>/knowledge/.
	SystemProjectKey = "knowledge"
	// SystemProjectName is the display name stored on the hidden system project record.
	SystemProjectName = "知识库工作区"
	// InboxSlug is the immutable directory slug of the built-in GTD inbox knowledge base.
	InboxSlug = "inbox"
	// InboxName is the default display name of the built-in inbox knowledge base.
	InboxName = "收集箱"
	// DefaultInboxDescription describes the role of the built-in inbox.
	DefaultInboxDescription = "会话中通过 MCP 手动保存的报告与结论默认落入此处，等待人工或 AI 协助整理归档。"
	// BuiltinMCPProviderSlug is the reserved MCP module slug for knowledge tools.
	BuiltinMCPProviderSlug = "knowledge"
	// AgentsMDFilename is the platform-managed guidance file under <dataDir>/knowledge/.
	AgentsMDFilename = "AGENTS.md"
)

var (
	// SlugPattern restricts custom knowledge base slugs to safe lowercase directory names.
	SlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

	ErrInvalidSlug        = errors.New("knowledge: invalid slug")
	ErrInvalidName        = errors.New("knowledge: invalid name")
	ErrInvalidPath        = errors.New("knowledge: invalid path")
	ErrInvalidExt         = errors.New("knowledge: only .md files are supported")
	ErrPathEscaped        = errors.New("knowledge: path escapes knowledge base root")
	ErrInvalidTarget      = errors.New("knowledge: invalid target path")
	ErrBaseNotFound       = errors.New("knowledge: knowledge base not found")
	ErrBaseExists         = errors.New("knowledge: knowledge base slug already exists")
	ErrInboxProtected     = errors.New("knowledge: inbox cannot be deleted or renamed")
	ErrNodeNotFound       = errors.New("knowledge: node not found")
	ErrNodeExists         = errors.New("knowledge: target already exists")
	ErrRootProtected      = errors.New("knowledge: knowledge base root cannot be deleted or moved")
)

// isAllowedExt centralizes allowed document extensions (v1 only permits .md).
func isAllowedExt(name string) bool {
	return strings.EqualFold(filepath.Ext(strings.TrimSpace(name)), ".md")
}

// WorkspaceInfo exposes the knowledge workspace context and fixed organizer agent.
type WorkspaceInfo struct {
	OrganizerProjectID uint   `json:"organizerProjectId"`
	OrganizerBackend   string `json:"organizerBackend"`
	RootPath           string `json:"rootPath"`
}

// KnowledgeBase is the JSON-stable DTO for a knowledge base entry.
type KnowledgeBase struct {
	ID          uint      `json:"id"`
	Slug        string    `json:"slug"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	IsInbox     bool      `json:"isInbox"`
	SortOrder   int       `json:"sortOrder"`
	DocCount    int       `json:"docCount"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// TreeNode represents a folder or .md file inside a knowledge base.
type TreeNode struct {
	Type      string     `json:"type"` // "folder" | "file"
	Name      string     `json:"name"`
	Path      string     `json:"path"`
	UpdatedAt string     `json:"updatedAt,omitempty"`
	Children  []TreeNode `json:"children,omitempty"`
}

// TreeResponse is returned by GET /api/knowledge/bases/:slug/tree.
type TreeResponse struct {
	KBSlug   string     `json:"kbSlug"`
	DocCount int        `json:"docCount"`
	Nodes    []TreeNode `json:"nodes"`
}

// Frontmatter captures parsed YAML metadata from the top of a Markdown document.
type Frontmatter struct {
	Title         string   `json:"title,omitempty" yaml:"title,omitempty"`
	CreatedAt     string   `json:"createdAt,omitempty" yaml:"created_at,omitempty"`
	SourceSession string   `json:"sourceSession,omitempty" yaml:"source_session,omitempty"`
	Tags          []string `json:"tags,omitempty" yaml:"tags,omitempty"`
	Kind          string   `json:"kind,omitempty" yaml:"kind,omitempty"`
	TargetKB      string   `json:"targetKb,omitempty" yaml:"target_kb,omitempty"`
	TargetPath    string   `json:"targetPath,omitempty" yaml:"target_path,omitempty"`
}

// SuggestionKind marks an inbox Markdown note as an edit suggestion comment.
const SuggestionKind = "suggestion"

// DocumentDetail is returned when reading or saving a Markdown document.
type DocumentDetail struct {
	KBSlug      string      `json:"kbSlug"`
	Path        string      `json:"path"`
	Name        string      `json:"name"`
	Content     string      `json:"content"`
	Frontmatter Frontmatter `json:"frontmatter"`
	UpdatedAt   string      `json:"updatedAt"`
}

// CreateBaseInput defines the payload for creating a custom knowledge base.
type CreateBaseInput struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// UpdateBaseInput defines the payload for updating a custom knowledge base.
type UpdateBaseInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// SaveDocInput defines the payload for creating or updating a document.
type SaveDocInput struct {
	Path       string `json:"path"`
	Content    string `json:"content"`
	CreateOnly bool   `json:"createOnly,omitempty"`
}

// CreateDirInput defines the payload for creating a subdirectory.
type CreateDirInput struct {
	Path string `json:"path"`
}

// RenameNodeInput defines the payload for renaming a file or folder.
type RenameNodeInput struct {
	KBSlug  string `json:"kbSlug"`
	OldPath string `json:"oldPath"`
	NewName string `json:"newName"`
}

// RenameNodeResult describes the resulting node after rename.
type RenameNodeResult struct {
	KBSlug  string `json:"kbSlug"`
	OldPath string `json:"oldPath"`
	NewPath string `json:"newPath"`
	Name    string `json:"name"`
	Type    string `json:"type"`
}

// MoveNodeInput defines the payload for moving a file or folder across or within knowledge bases.
type MoveNodeInput struct {
	SourceKBSlug string `json:"sourceKbSlug"`
	SourcePath   string `json:"sourcePath"`
	TargetKBSlug string `json:"targetKbSlug"`
	TargetDir    string `json:"targetDir"`
	NewName      string `json:"newName,omitempty"`
}

// MoveNodeResult describes the resulting node after move.
type MoveNodeResult struct {
	SourceKBSlug string `json:"sourceKbSlug"`
	SourcePath   string `json:"sourcePath"`
	TargetKBSlug string `json:"targetKbSlug"`
	TargetPath   string `json:"targetPath"`
	Name         string `json:"name"`
	Type         string `json:"type"`
}

// SaveToInboxInput defines the input for saving a Markdown report into inbox/.
type SaveToInboxInput struct {
	Title         string   `json:"title"`
	Content       string   `json:"content"`
	Tags          []string `json:"tags,omitempty"`
	Filename      string   `json:"filename,omitempty"`
	SourceSession string   `json:"-"`
}

// SaveToInboxResult reports the persisted inbox document location.
type SaveToInboxResult struct {
	KBSlug   string `json:"kb_slug"`
	Filename string `json:"filename"`
	Path     string `json:"path"`
}

// SuggestEditInput defines the payload for submitting a knowledge document edit suggestion.
type SuggestEditInput struct {
	KB            string   `json:"kb"`
	Path          string   `json:"path"`
	Title         string   `json:"title"`
	Suggestion    string   `json:"suggestion"`
	Tags          []string `json:"tags,omitempty"`
	SourceSession string   `json:"-"`
}

// SuggestEditResult reports the persisted suggestion note and its target link.
type SuggestEditResult struct {
	KBSlug     string `json:"kb_slug"`
	Filename   string `json:"filename"`
	Path       string `json:"path"`
	TargetKB   string `json:"target_kb"`
	TargetPath string `json:"target_path"`
	TargetURL  string `json:"target_url"`
}

// DocSuggestion represents an edit suggestion comment linked to a knowledge document.
type DocSuggestion struct {
	InboxPath     string   `json:"inboxPath"`
	Title         string   `json:"title"`
	Content       string   `json:"content"`
	TargetKB      string   `json:"targetKb"`
	TargetPath    string   `json:"targetPath"`
	TargetURL     string   `json:"targetUrl"`
	SourceSession string   `json:"sourceSession,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	CreatedAt     string   `json:"createdAt,omitempty"`
}

// DocumentChangeKind identifies the lifecycle event emitted for future indexing extensions.
type DocumentChangeKind string

const (
	DocumentSaved   DocumentChangeKind = "saved"
	DocumentRenamed DocumentChangeKind = "renamed"
	DocumentMoved   DocumentChangeKind = "moved"
	DocumentDeleted DocumentChangeKind = "deleted"
)

// DocumentChangedEvent is passed to registered DocumentChangeListener hooks.
type DocumentChangedEvent struct {
	Kind         DocumentChangeKind
	KBSlug       string
	RelPath      string
	PrevKBSlug   string
	PrevRelPath  string
}

// DocumentChangeListener receives notifications when knowledge documents change.
type DocumentChangeListener func(event DocumentChangedEvent)
