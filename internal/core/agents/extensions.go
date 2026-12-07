package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// ErrReplyExpired reports a permission or form reply whose target is already
// gone: the request id is unknown, or it was already answered or cancelled. A
// backend wraps its own "not pending" answer with it, so the session layer can
// turn it into an expired reply (HTTP 409) without knowing the backend.
var ErrReplyExpired = errors.New("agents: reply target is no longer pending")

// ErrHistoryImageNotFound reports an image id that does not exist in the
// session transcript (or whose body was not retained by the adapter).
var ErrHistoryImageNotFound = errors.New("agents: history image not found")

// PermissionRequest is a pending tool approval the backend is waiting on. It
// carries identity and human-readable context only.
type PermissionRequest struct {
	ID        string   `json:"id"`
	SessionID string   `json:"sessionID"`
	Action    string   `json:"action"`
	Resources []string `json:"resources"`
	Message   string   `json:"message,omitempty"`
}

// FormInfo is a pending question form the backend is waiting on. Its fields
// stay opaque to the platform, which only relays them to the workbench.
type FormInfo struct {
	ID        string          `json:"id"`
	SessionID string          `json:"sessionID"`
	Title     string          `json:"title"`
	Fields    json.RawMessage `json:"fields,omitempty"`
}

// PermissionReplier is the optional extension for backends that can pause a
// tool call for approval and accept form answers. It is separate from
// AgentAdapter so a backend without the feature does not implement it.
// Callers assert it and report ErrUnsupportedCapability when it is absent.
type PermissionReplier interface {
	ListPermissions(ctx context.Context, ref SessionRef) ([]PermissionRequest, error)
	ReplyPermission(ctx context.Context, ref SessionRef, requestID, decision, message string) error
	ListForms(ctx context.Context, ref SessionRef) ([]FormInfo, error)
	ReplyForm(ctx context.Context, ref SessionRef, formID string, answer map[string]any) error
}

// RawEventOpener is the optional extension that exposes a backend's untouched
// event byte stream. The platform proxies bytes and the frontend projects
// events; the platform itself never interprets them.
type RawEventOpener interface {
	OpenRawEvents(ctx context.Context) (io.ReadCloser, error)
}

// CommandCategory describes the nature of a platform-designed command.
type CommandCategory string

const (
	// CommandCategoryAction indicates a functional command (e.g. compact) that triggers
	// a dedicated session capability rather than sending a prompt to the LLM.
	CommandCategoryAction CommandCategory = "action"
	// CommandCategoryPrompt indicates a prompt injection command that injects a
	// prompt template into the conversation turn loop.
	CommandCategoryPrompt CommandCategory = "prompt"
)

// PlatformCommand is a slash command designed and managed by the platform.
// Commands are not synchronized from downstream agent backends; the platform owns
// their definition, categorization, and dispatch logic.
type PlatformCommand struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	Category     CommandCategory `json:"category"`
	ArgumentHint string          `json:"argumentHint,omitempty"`
}

// AgentCommand is an alias for PlatformCommand for compatibility across the codebase.
type AgentCommand = PlatformCommand

// CommandInvocation specifies a slash command invocation dispatched to a backend.
type CommandInvocation struct {
	Name      string `json:"name"`
	RawInput  string `json:"rawInput"`
	Arguments string `json:"arguments"`
}

// CommandExecutionResult holds the immediate outcome of a non-streaming command execution.
type CommandExecutionResult struct {
	Handled bool   `json:"handled"`
	Output  string `json:"output,omitempty"`
	Error   string `json:"error,omitempty"`
}

// SessionCompactor is the extension for agent backends that support
// manual context compaction.
type SessionCompactor interface {
	CompactSession(ctx context.Context, ref SessionRef, instructions string) error
}

// SessionTurnDetector is the optional extension for agent backends that can
// actively check whether an agent-native session is running a turn.
type SessionTurnDetector interface {
	DetectTurn(ctx context.Context, ref SessionRef) (bool, error)
}

// SessionCommandLister is the optional extension for backends (such as ACP)
// that advertise native per-session slash commands dynamically.
type SessionCommandLister interface {
	ListSessionCommands(ctx context.Context, ref SessionRef) ([]PlatformCommand, error)
}

// PrewarmSessionOptions configures a lightweight pre-send draft session.
type PrewarmSessionOptions struct {
	PermissionMode string `json:"permissionMode,omitempty"`
}

// PrewarmSessionResult captures live session-scoped models and slash commands
// discovered when pre-opening a draft session before the first turn.
type PrewarmSessionResult struct {
	DraftID         string            `json:"draftId"`
	NativeSessionID string            `json:"nativeSessionId,omitempty"`
	Models          []ModelInfo       `json:"models,omitempty"`
	Commands        []PlatformCommand `json:"commands,omitempty"`
	DefaultModel    string            `json:"defaultModel,omitempty"`
}

// SessionPrewarmer is the optional extension for backends that support pre-opening
// a reusable draft session before the user sends the first message.
type SessionPrewarmer interface {
	PrewarmSession(ctx context.Context, instanceID string, options PrewarmSessionOptions) (*PrewarmSessionResult, error)
	DiscardPrewarmSession(ctx context.Context, instanceID string, draftID string) error
}

// HistoryImageRequest names one image inside an agent-native transcript.
type HistoryImageRequest struct {
	// Directory is the working directory the agent operated in.
	Directory string
	// SessionID is the agent-native session identifier.
	SessionID string
	// ImageID is the opaque id carried by ImageAttachment.ID in history.
	ImageID string
}

// Validate reports whether the request can address a transcript image.
func (r HistoryImageRequest) Validate() error {
	if r.Directory == "" || r.SessionID == "" || r.ImageID == "" {
		return fmt.Errorf("%w: incomplete history image request", ErrInvalidHistoryRequest)
	}
	return nil
}

// HistoryImageReader is the optional half of the history contract: an adapter
// implements it when it can serve one image from a transcript on demand, so a
// history response can omit the base64 body and expose a URL instead.
//
// It is separate from HistoryReader so backends whose transcripts carry no
// images (pi, deepseek) do not have to implement it.
type HistoryImageReader interface {
	ReadHistoryImage(ctx context.Context, request HistoryImageRequest) (ImageAttachment, error)
}

// UsageBucket reports quota or usage in one tracking window (e.g. weekly or 5h).
type UsageBucket struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Description       string  `json:"description,omitempty"`
	Window            string  `json:"window,omitempty"`
	RemainingFraction float64 `json:"remainingFraction"`
	ResetTime         string  `json:"resetTime,omitempty"`
}

// UsageGroup groups several buckets sharing a quota pool.
type UsageGroup struct {
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	Buckets     []UsageBucket `json:"buckets"`
}

// UsageReport is the normalized quota and usage outcome for an agent backend.
type UsageReport struct {
	Backend     BackendID    `json:"backend"`
	Description string       `json:"description,omitempty"`
	Groups      []UsageGroup `json:"groups,omitempty"`
	RawOutput   string       `json:"rawOutput,omitempty"`
	UpdatedAt   time.Time    `json:"updatedAt"`
}

// UsageReporter is the optional extension for agent backends that can report
// quota and usage statistics (e.g. agy's /usage output).
type UsageReporter interface {
	GetUsage(ctx context.Context) (*UsageReport, error)
}

// MCPGatewayConfig describes the platform's unified MCP endpoint handed to
// external agent adapters for local configuration synchronization.
type MCPGatewayConfig struct {
	ServerName  string
	URL         string
	BearerToken string
}

// MCPSyncStatus reports the synchronization state of an external agent's
// native MCP configuration for the platform gateway.
type MCPSyncStatus struct {
	Supported   bool   `json:"supported"`
	Configured  bool   `json:"configured"`
	Synced      bool   `json:"synced"`
	AutoMounted bool   `json:"autoMounted,omitempty"`
	ConfigPath  string `json:"configPath,omitempty"`
	URL         string `json:"url,omitempty"`
	Error       string `json:"error,omitempty"`
}

// MCPAutoInjector is an optional marker for backends that automatically inject
// the platform's unified MCP gateway per session (e.g. via ACP session/new)
// rather than mutating external config files via MCPConfigSyncer.
type MCPAutoInjector interface {
	MCPAutoInjected() bool
}

// MCPConfigSyncer is the optional extension for external agent backends that can
// mount the platform's unified MCP gateway into their native configuration.
type MCPConfigSyncer interface {
	SyncMCPConfig(ctx context.Context, cfg MCPGatewayConfig) (MCPSyncStatus, error)
	RemoveMCPConfig(ctx context.Context, serverName string) (MCPSyncStatus, error)
	MCPConfigStatus(ctx context.Context, serverName string, expectedURL string) (MCPSyncStatus, error)
}
