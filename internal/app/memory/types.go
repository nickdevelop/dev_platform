package memory

import (
	"context"
	"errors"
	"time"

	"devplatform/internal/app/modelconfig"
)

// Scopes define memory visibility and isolation boundaries.
const (
	ScopeGlobal  = "global"
	ScopeProject = "project"
	ScopeAll     = "all"
)

// Categories classify long-term memory entries.
const (
	CategoryPreference = "preference"
	CategoryFact       = "fact"
	CategoryDecision   = "decision"
	CategoryExperience = "experience"
)

// Sources record how a memory entry originated.
const (
	SourceManual      = "manual"
	SourceAgent       = "agent"
	SourceAutoExtract = "auto_extract"
)

// Service errors mapped to HTTP statuses by handlers.
var (
	ErrMemoryNotFound = errors.New("memory: not found")
	ErrInvalidMemory  = errors.New("memory: invalid memory payload")
	ErrInvalidPolicy  = errors.New("memory: invalid memory policy")
)

// MemoryDTO is the JSON-stable API representation of one memory entry.
type MemoryDTO struct {
	ID              uint       `json:"id"`
	Scope           string     `json:"scope"`
	ProjectID       uint       `json:"projectId"`
	ProjectName     string     `json:"projectName,omitempty"`
	Category        string     `json:"category"`
	Title           string     `json:"title"`
	Content         string     `json:"content"`
	Tags            []string   `json:"tags"`
	Importance      int        `json:"importance"`
	Source          string     `json:"source"`
	SourceSessionID string     `json:"sourceSessionId,omitempty"`
	DedupKey        string     `json:"dedupKey,omitempty"`
	HasEmbedding    bool       `json:"hasEmbedding"`
	EmbeddingModel  string     `json:"embeddingModel,omitempty"`
	HitCount        int        `json:"hitCount"`
	LastUsedAt      *time.Time `json:"lastUsedAt,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

// CreateInput creates a new memory entry.
type CreateInput struct {
	Scope           string   `json:"scope"`
	ProjectID       uint     `json:"projectId"`
	WorkspacePath   string   `json:"workspacePath,omitempty"`
	Category        string   `json:"category"`
	Title           string   `json:"title"`
	Content         string   `json:"content"`
	Tags            []string `json:"tags"`
	Importance      int      `json:"importance"`
	Source          string   `json:"source,omitempty"`
	SourceSessionID string   `json:"sourceSessionId,omitempty"`
	DedupKey        string   `json:"dedupKey,omitempty"`
}

// UpdateInput updates an existing memory entry.
type UpdateInput struct {
	Scope      *string  `json:"scope"`
	ProjectID  *uint    `json:"projectId"`
	Category   *string  `json:"category"`
	Title      *string  `json:"title"`
	Content    *string  `json:"content"`
	Tags       []string `json:"tags"`
	HasTags    bool     `json:"-"`
	Importance *int     `json:"importance"`
}

// ListQuery filters memory listings for management UIs.
type ListQuery struct {
	Scope     string
	ProjectID uint
	Category  string
	Keyword   string
	Limit     int
	Offset    int
}

// SearchQuery requests hybrid memory recall.
type SearchQuery struct {
	Query         string  `json:"query"`
	Scope         string  `json:"scope"`
	ProjectID     uint    `json:"projectId"`
	WorkspacePath string  `json:"workspacePath,omitempty"`
	Category      string  `json:"category"`
	Limit         int     `json:"limit"`
	MinScore      float64 `json:"minScore"`
}

// SearchResult wraps one matched memory with its relevance score.
type SearchResult struct {
	Memory      MemoryDTO `json:"memory"`
	Score       float64   `json:"score"`
	MatchReason string    `json:"matchReason"`
}

// PolicyConfig stores platform-wide memory system behavior.
type PolicyConfig struct {
	Enabled          bool    `json:"enabled"`
	EmbeddingModelID uint    `json:"embeddingModelId"`
	AutoRecall       bool    `json:"autoRecall"`
	RecallTopK       int     `json:"recallTopK"`
	RecallMinScore   float64 `json:"recallMinScore"`
	AutoExtract      bool    `json:"autoExtract"`
	ExtractModelID   uint    `json:"extractModelId"`
	UpdatedAt        string  `json:"updatedAt,omitempty"`
}

// DefaultPolicyConfig returns the default platform memory policy.
func DefaultPolicyConfig() PolicyConfig {
	return PolicyConfig{
		Enabled:          true,
		EmbeddingModelID: 0,
		AutoRecall:       true,
		RecallTopK:       5,
		RecallMinScore:   0.22,
		AutoExtract:      false,
		ExtractModelID:   0,
	}
}

// ReindexResult reports the outcome of a vector reindex run.
type ReindexResult struct {
	Total   int `json:"total"`
	Updated int `json:"updated"`
	Skipped int `json:"skipped"`
	Failed  int `json:"failed"`
}

// ExtractRequest carries a completed conversation turn for background memory extraction.
type ExtractRequest struct {
	ProjectID     uint
	WorkspacePath string
	SessionID     string
	UserText      string
	AssistantText string
	SourceLabel   string
}

// EmbeddingResolver resolves configured embedding models.
type EmbeddingResolver interface {
	ResolveEmbeddingModel(id uint) (modelconfig.ResolvedEmbeddingModel, error)
}

// LLMResolver resolves configured LLM models for async memory extraction.
type LLMResolver interface {
	ResolveModel(id uint) (modelconfig.ResolvedModel, error)
}

// ProjectResolver maps workspace paths and project IDs to platform projects.
type ProjectResolver interface {
	ResolveProjectByPath(path string) (projectID uint, projectName string, ok bool)
	ProjectName(projectID uint) string
}

// Completer abstracts single-shot text completion for async extraction.
type Completer interface {
	Complete(ctx context.Context, baseURL, apiKey, modelID, systemPrompt, userPrompt string, maxTokens int) (string, error)
}
