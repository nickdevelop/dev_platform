// Package agents defines the backend-neutral contracts of the agent session
// workbench: backend identifiers, the capability declaration every adapter
// must make, the instance and session reference models, the normalized event
// union, and the AgentAdapter interface that the opencode and pi backends
// implement.
//
// The package is deliberately implementation-free. It is the vocabulary the
// registry, the lifecycle owner and the per-backend adapters share; nothing
// here talks to an agent process or a database. Every type is JSON-stable and
// free of persistence concerns: the platform keeps only indexes and ID
// mappings, while agent-native session data stays inside the agent.
package agents

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Sentinel errors reported by the contract validation helpers. Callers can
// test for them with errors.Is; implementations wrap them with context.
var (
	// ErrUnknownBackend reports a backend identifier the platform does not
	// know.
	ErrUnknownBackend = errors.New("agents: unknown backend")
	// ErrInvalidInstance reports an instance record that violates the
	// contract (empty identity, unknown backend, unknown status or missing
	// timestamps).
	ErrInvalidInstance = errors.New("agents: invalid instance")
	// ErrInvalidSessionRef reports a session reference that does not name a
	// backend, instance and agent-native session id.
	ErrInvalidSessionRef = errors.New("agents: invalid session reference")
	// ErrInvalidEvent reports a normalized event that violates the contract
	// (missing envelope field, unknown type or inconsistent payload).
	ErrInvalidEvent = errors.New("agents: invalid normalized event")
	// ErrRawEventTooLarge reports a backend JSON blob beyond the contract
	// size bound.
	ErrRawEventTooLarge = errors.New("agents: raw event exceeds size bound")
	// ErrInvalidHistoryRequest reports a history read that does not name both
	// a working directory and an agent-native session id.
	ErrInvalidHistoryRequest = errors.New("agents: invalid history request")
	// ErrInvalidHistoryCursor reports a history page cursor that is malformed
	// or outside the current transcript. Cursors are opaque to clients; a
	// stale one usually means the agent rewrote its transcript.
	ErrInvalidHistoryCursor = errors.New("agents: invalid history cursor")
)

// BackendID identifies an agent backend supported by the workbench. The
// constants are the stable wire values shared by the registry, the adapters
// and the platform indexes.
type BackendID string

const (
	// BackendOpenCodeV2 is the opencode backend, driven through its v2 API.
	BackendOpenCodeV2 BackendID = "opencode-v2"
	// BackendPi is the pi backend, driven through its CLI.
	BackendPi BackendID = "pi"
	// BackendDeepSeek is the deepseek-harness backend, driven through its dsh runtime.
	BackendDeepSeek BackendID = "deepseek"
	// BackendBuiltin is the platform's embedded agent: it runs in-process,
	// drives OpenAI-compatible model endpoints directly and persists its
	// session transcripts in the platform database. It is the fallback
	// backend for machines without an external agent CLI.
	BackendBuiltin BackendID = "builtin"
	// BackendAgy is the Antigravity CLI backend, driven through its stream-json CLI.
	BackendAgy BackendID = "agy"
)

// Valid reports whether the backend id is one the platform knows.
func (b BackendID) Valid() bool {
	switch b {
	case BackendOpenCodeV2, BackendPi, BackendDeepSeek, BackendBuiltin, BackendAgy:
		return true
	default:
		return false
	}
}

// Capabilities declares what a backend adapter actually supports. Every field
// is an explicit boolean so that a capability the backend lacks is visibly
// false: callers must never expose a control — a stop button, a model picker,
// a streaming view — for a capability the backend did not declare.
//
// The zero value declares nothing and is the correct starting point for a
// backend that must opt in to each feature.
type Capabilities struct {
	// Streaming reports whether assistant messages arrive incrementally
	// while they are being produced.
	Streaming bool `json:"streaming"`
	// SessionDiscovery reports whether existing agent-native sessions can be
	// listed (ListSessions).
	SessionDiscovery bool `json:"sessionDiscovery"`
	// SessionContinue reports whether an existing agent-native session can
	// be resumed (ContinueSession).
	SessionContinue bool `json:"sessionContinue"`
	// Stop reports whether a running instance can be stopped through the
	// adapter (StopInstance).
	Stop bool `json:"stop"`
	// ModelSelection reports whether a model can be chosen for sessions or
	// individual messages (CreateSessionOptions.Model and
	// SendMessageRequest.Model).
	ModelSelection bool `json:"modelSelection"`
	// ToolCallEvents reports whether the backend surfaces tool call and tool
	// result events on the event stream.
	ToolCallEvents bool `json:"toolCallEvents"`
	// ToolConfirmation reports whether the backend can pause a tool call and
	// wait for the user to confirm it.
	ToolConfirmation bool `json:"toolConfirmation"`
	// Interrupt reports whether the current turn of one session can be
	// interrupted through the adapter (Interrupt) without stopping the
	// instance or its other sessions.
	Interrupt bool `json:"interrupt"`
	// SessionHistory reports whether an existing agent-native session's prior
	// turns can be read (HistoryReader). A backend that does not declare it
	// must not be asked for history, and the workbench must not offer a
	// history view for it.
	SessionHistory bool `json:"sessionHistory"`
	// RawEvents reports whether the backend's untouched event stream can be
	// proxied to the workbench (RawEventOpener). It drives backend-specific
	// views only; the platform never interprets the bytes.
	RawEvents bool `json:"rawEvents"`
	// SessionPrewarm reports whether the backend supports pre-opening a
	// lightweight draft session before the first turn to discover live
	// session-scoped models and native slash commands.
	SessionPrewarm bool `json:"sessionPrewarm"`
	// SessionReference reports whether the backend can resolve referenced
	// session context via the platform MCP tool (session_read).
	SessionReference bool `json:"sessionReference"`
	// PlanMode reports whether the backend supports explicit "plan" (read-only
	// planning) vs "build" (execution) mode switching per session/turn.
	PlanMode bool `json:"planMode,omitempty"`
}

// ModelInfo is one model an agent can run, as the backend reports it. ID is
// the value SendMessageRequest.Model and CreateSessionOptions.Model accept:
// "provider/model", or "provider/model#variant" for a model variant.
// ContextLimit is the model's context window in tokens, when the backend
// reports one; nil means unknown and callers must not render a percentage.
type ModelInfo struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Provider       string   `json:"provider"`
	Variants       []string `json:"variants,omitempty"`
	ContextLimit   *int     `json:"contextLimit,omitempty"`
	SupportsImages bool     `json:"supportsImages"`
	Enabled        bool     `json:"enabled"`
}

// ImageAttachment represents an image attachment sent with a turn, or one
// replayed from an agent-native transcript. Data is base64; URL is set instead
// when the platform exposes the image through a lazy history endpoint.
type ImageAttachment struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	Data      string `json:"data"`
	Size      int64  `json:"size"`
	URL       string `json:"url,omitempty"`
}

// InstanceStatus is the lifecycle state of an adapter-managed instance.
type InstanceStatus string

const (
	// InstanceStarting marks an instance whose backend is being launched or
	// attached but is not usable yet.
	InstanceStarting InstanceStatus = "starting"
	// InstanceRunning marks a usable instance.
	InstanceRunning InstanceStatus = "running"
	// InstanceStopped marks an instance that ended cleanly, or that was
	// never started.
	InstanceStopped InstanceStatus = "stopped"
	// InstanceFailed marks an instance that ended or failed to start with an
	// error.
	InstanceFailed InstanceStatus = "failed"
)

// instanceTransitions lists the status changes the contract allows. Anything
// not reachable from here must go through an intermediate state: a stopped
// instance becomes running only by starting again, and a failed instance must
// be acknowledged as stopped before it can restart.
var instanceTransitions = map[InstanceStatus][]InstanceStatus{
	InstanceStarting: {InstanceRunning, InstanceFailed, InstanceStopped},
	InstanceRunning:  {InstanceStopped, InstanceFailed},
	InstanceStopped:  {InstanceStarting},
	InstanceFailed:   {InstanceStopped},
}

// Valid reports whether the status is one of the defined instance states.
func (s InstanceStatus) Valid() bool {
	_, ok := instanceTransitions[s]
	return ok
}

// CanTransitionTo reports whether moving from s to target is a valid
// instance lifecycle transition.
func (s InstanceStatus) CanTransitionTo(target InstanceStatus) bool {
	for _, next := range instanceTransitions[s] {
		if next == target {
			return true
		}
	}
	return false
}

// Instance is one adapter-managed agent backend occurrence: a running (or
// startable) opencode server session or pi CLI process, scoped to a working
// directory. The platform persists only the identity mapping; the record
// itself lives with the registry and the adapter that produced it.
type Instance struct {
	// ID is the platform-wide unique instance identifier.
	ID string `json:"id"`
	// Backend names the agent backend this instance runs.
	Backend BackendID `json:"backend"`
	// Directory is the working directory the agent operates in. It is an
	// already-authorized platform path; adapters must not re-derive it from
	// user input.
	Directory string `json:"directory"`
	// Status is the current lifecycle state.
	Status InstanceStatus `json:"status"`
	// Endpoint is the base URL of a server-based backend, when one exists.
	// CLI backends leave it empty.
	Endpoint string `json:"endpoint,omitempty"`
	// CreatedAt and UpdatedAt are the record's lifecycle timestamps.
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Validate reports whether the instance record satisfies the contract.
func (i Instance) Validate() error {
	if i.ID == "" {
		return fmt.Errorf("%w: instance id is empty", ErrInvalidInstance)
	}
	if !i.Backend.Valid() {
		return fmt.Errorf("%w: unknown backend %q", ErrUnknownBackend, i.Backend)
	}
	if i.Directory == "" {
		return fmt.Errorf("%w: directory is empty", ErrInvalidInstance)
	}
	if !i.Status.Valid() {
		return fmt.Errorf("%w: unknown status %q", ErrInvalidInstance, i.Status)
	}
	if i.CreatedAt.IsZero() {
		return fmt.Errorf("%w: created timestamp is zero", ErrInvalidInstance)
	}
	if i.UpdatedAt.IsZero() {
		return fmt.Errorf("%w: updated timestamp is zero", ErrInvalidInstance)
	}
	return nil
}

// SessionRef names an agent-native session. It is the only thing the platform
// needs to keep about a conversation: which backend, which instance, and the
// agent's own session id. Title is agent-reported display data carried
// through for the UI — the platform persists just the ID mapping and never
// treats agent-native fields as its own state.
type SessionRef struct {
	// InstanceID is the instance the session belongs to.
	InstanceID string `json:"instanceId"`
	// Backend names the agent backend owning the session; it must match the
	// instance's backend.
	Backend BackendID `json:"backend"`
	// SessionID is the agent-native session identifier.
	SessionID string `json:"sessionId"`
	// Title is the agent-reported display title, when it has one.
	Title string `json:"title,omitempty"`
	// Preview is agent-derived fallback display text (the first user
	// message), not an explicit name: consumers must never let it
	// overwrite an explicit title.
	Preview string `json:"preview,omitempty"`
}

// Validate reports whether the session reference satisfies the contract.
func (s SessionRef) Validate() error {
	if s.InstanceID == "" {
		return fmt.Errorf("%w: instance id is empty", ErrInvalidSessionRef)
	}
	if !s.Backend.Valid() {
		return fmt.Errorf("%w: unknown backend %q", ErrUnknownBackend, s.Backend)
	}
	if s.SessionID == "" {
		return fmt.Errorf("%w: session id is empty", ErrInvalidSessionRef)
	}
	return nil
}

// ListHistoryRequest scopes a read of an agent-native session's prior turns.
// Directory is an already-authorized platform path and SessionID is the
// agent's own session identifier; the pair is what a transcript is stored
// under, so neither may be empty.
type ListHistoryRequest struct {
	// Directory is the working directory the agent operated in.
	Directory string `json:"directory"`
	// SessionID is the agent-native session identifier.
	SessionID string `json:"sessionId"`
	// Limit asks for one page of at most this many events, aligned to a user
	// turn boundary. Zero preserves the legacy behavior: the most recent
	// MaxHistoryEvents events with Truncated reporting the hard bound.
	Limit int `json:"limit,omitempty"`
	// Before is the opaque cursor returned as HistoryResult.NextCursor by the
	// previous page. It is only meaningful together with Limit.
	Before string `json:"before,omitempty"`
}

// Validate reports whether the history request names both the directory and
// the session it reads.
func (r ListHistoryRequest) Validate() error {
	if r.Directory == "" {
		return fmt.Errorf("%w: directory is empty", ErrInvalidHistoryRequest)
	}
	if r.SessionID == "" {
		return fmt.Errorf("%w: session id is empty", ErrInvalidHistoryRequest)
	}
	return nil
}

// StartInstanceRequest asks an adapter to bring up one instance of its
// backend in a working directory.
type StartInstanceRequest struct {
	// Directory is the working directory for the agent. It must be an
	// already-authorized platform path.
	Directory string `json:"directory"`
}

// CreateSessionOptions carries the optional parameters of CreateSession.
// Fields a backend cannot honor must be rejected or ignored according to its
// declared Capabilities — never silently pretended to work.
type CreateSessionOptions struct {
	// Title is a display title for the new session, when the backend
	// supports naming sessions.
	Title string `json:"title,omitempty"`
	// Model selects the agent model, when the backend declared
	// Capabilities.ModelSelection.
	Model string `json:"model,omitempty"`
	// PermissionMode optionally overrides the backend's global permission mode
	// for this session (e.g. "confirm" or "auto"). Empty preserves the default.
	PermissionMode string `json:"permissionMode,omitempty"`
	// DraftID optionally promotes a prewarmed draft session returned by
	// SessionPrewarmer.PrewarmSession instead of opening a fresh session.
	DraftID string `json:"draftId,omitempty"`
	// ExecutionMode selects the session's initial execution mode ("build" or
	// "plan") when the backend declares Capabilities.PlanMode.
	ExecutionMode string `json:"executionMode,omitempty"`
}

// SendMessageRequest is one user turn sent to an agent session. The adapter
// returns once the backend accepted the message; the assistant's reply, tool
// activity and errors arrive through the event stream.
type SendMessageRequest struct {
	// Text is the message body sent to the agent.
	Text string `json:"text"`
	// Model overrides the model for this message, when the backend declared
	// Capabilities.ModelSelection.
	Model string `json:"model,omitempty"`
	// PermissionMode optionally overrides the permission mode for this session/turn
	// (e.g. "confirm" or "auto"). Empty preserves the session or backend default.
	PermissionMode string `json:"permissionMode,omitempty"`
	// ExecutionMode optionally switches the execution mode for this session/turn
	// ("build" or "plan") when the backend declares Capabilities.PlanMode.
	ExecutionMode string `json:"executionMode,omitempty"`
	// FormPolicy controls interactive elicitation/form handling for this session/turn
	// ("disabled", "interactive", or "delegated").
	FormPolicy string `json:"formPolicy,omitempty"`
	// Images carries optional image attachments sent with this turn.
	Images []ImageAttachment `json:"images,omitempty"`
	// OnNativeSessionBound is set when the session's native id may only be
	// known once the backend starts it (a session created before its first
	// turn). The adapter calls it once with the resolved id before the turn
	// is delivered, so the caller indexes the id before any event carrying it
	// is forwarded. A returned error aborts the send.
	OnNativeSessionBound func(nativeSessionID string) error `json:"-"`
}

// AgentAdapter is the contract every agent backend implements so the
// workbench can treat opencode and pi uniformly. Implementations own the
// backend-specific mechanics; they must not build shell command strings from
// user input, log secrets, or block indefinitely: every method honors the
// context, returning its cancellation or deadline error when the context is
// done.
type AgentAdapter interface {
	// Capabilities declares what this backend supports. It is pure data: it
	// must not touch the backend or the filesystem, and it must be stable for
	// the life of the adapter.
	Capabilities() Capabilities

	// Probe reports whether the backend is usable on this machine right now
	// (installed binary, reachable server). It must not start anything.
	Probe(ctx context.Context) error

	// StartInstance launches a new instance of the backend in the requested
	// directory and returns it in the InstanceStarting or InstanceRunning
	// state. Implementations report the endpoint for server-based backends.
	StartInstance(ctx context.Context, request StartInstanceRequest) (*Instance, error)

	// StopInstance terminates a running instance. Implementations whose
	// backend cannot stop an instance (Capabilities.Stop is false) must
	// reject the call instead of pretending it worked.
	StopInstance(ctx context.Context, instanceID string) error

	// ListSessions returns the agent-native sessions the backend knows for
	// the instance. Requires Capabilities.SessionDiscovery.
	ListSessions(ctx context.Context, instanceID string) ([]SessionRef, error)

	// CreateSession starts a new agent-native session on the instance and
	// returns its reference.
	CreateSession(ctx context.Context, instanceID string, options CreateSessionOptions) (*SessionRef, error)

	// ContinueSession re-attaches to an existing agent-native session so
	// subsequent messages extend it, and returns the refreshed reference.
	// Requires Capabilities.SessionContinue.
	ContinueSession(ctx context.Context, ref SessionRef) (*SessionRef, error)

	// SendMessage delivers one user turn to the session. Replies and tool
	// activity are observed through Subscribe, never through the return
	// value.
	SendMessage(ctx context.Context, ref SessionRef, message SendMessageRequest) error

	// Subscribe returns the instance's normalized event stream. Events on
	// the channel carry per-instance increasing Sequence values and are
	// delivered in sequence order. The adapter closes the channel when the
	// subscription ends — because the context is canceled, the instance is
	// gone, or the backend stream terminated — and any error terminates the
	// stream through an EventError event before closing.
	Subscribe(ctx context.Context, instanceID string) (<-chan NormalizedEvent, error)

	// ListModels returns the models the backend offers as seen from a working
	// directory. Requires Capabilities.ModelSelection.
	//
	// The platform calls this only for an explicit refresh and persists the
	// result; normal reads never ask the backend. The catalog is the backend's,
	// not an instance's: opencode answers from its machine-wide service, pi from
	// its own configuration. A caller with no instance yet must be able to ask,
	// so an adapter must never require a running instance here.
	//
	// directory is an already-authorized platform path a backend may use to
	// scope its list and must never re-derive from user input. An empty
	// directory means the platform-wide scope: the adapter must use its own
	// default context rather than reject the call. A backend whose catalog
	// ignores the directory simply does not read it.
	ListModels(ctx context.Context, directory string) ([]ModelInfo, error)

	// Interrupt ends the current turn of one session and leaves the instance
	// and its other sessions running. Requires Capabilities.Interrupt.
	Interrupt(ctx context.Context, ref SessionRef) error
}

// BackendCloser is an optional interface implemented by adapters that manage
// background host processes (e.g. shared daemons) and need to release them
// when the platform shuts down.
type BackendCloser interface {
	Close(ctx context.Context) error
}

// HistoryResult is the outcome of a history read: the session's prior events,
// oldest first, and whether an older part of the transcript was left out. The
// reader that bounded the read reports it, because only it knows whether
// anything was dropped.
type HistoryResult struct {
	// Events are the replayed events, oldest first, bounded by the requested
	// page or by MaxHistoryEvents for a legacy read, and renumbered from one.
	Events []NormalizedEvent
	// Truncated reports that the reader could not return the whole requested
	// window (a hard bound or a partial transcript read). It no longer means
	// "more pages exist"; HasMore carries that.
	Truncated bool
	// HasMore reports that older events exist before this page.
	HasMore bool
	// NextCursor is the opaque cursor to pass as Before for the next older
	// page. It is empty when HasMore is false.
	NextCursor string
}

// HistoryReader is the optional half of the adapter contract: an adapter
// implements it when Capabilities.SessionHistory is true, so the workbench can
// read an existing agent-native session's prior turns.
//
// It is deliberately separate from AgentAdapter and deliberately carries no
// instance id. History lives in the agent's own storage, so reading it needs
// only the working directory and the agent-native session id — which is also
// what lets a caller replay a session whose original instance is gone.
type HistoryReader interface {
	// ListHistory returns the session's prior turns, oldest first, bounded
	// by MaxHistoryEvents.
	//
	// The returned events carry Backend, Sequence, Timestamp and exactly one
	// typed payload; InstanceID and SessionID are left empty because the
	// request names neither. Callers that need a complete envelope (for
	// Validate) stamp the instance and session identity themselves.
	ListHistory(ctx context.Context, request ListHistoryRequest) (HistoryResult, error)
}
