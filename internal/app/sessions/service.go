package sessions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"devplatform/internal/app/database"
	"devplatform/internal/app/events"
	"devplatform/internal/app/instances"
	"devplatform/internal/app/sessions/store"
	"devplatform/internal/app/sessions/turns"
	"devplatform/internal/core/agents"
	"gorm.io/gorm"
)

// SessionKind identifies whether a session index row backs a single agent backend
// ("agent") or a platform multi-agent collaborative workflow ("collab").
type SessionKind string

const (
	SessionKindAgent  SessionKind = "agent"
	SessionKindCollab SessionKind = "collab"
)

// SessionStatus is the platform's view of a session's run state. It is derived
// from the owning instance's lifecycle plus an explicit platform stop; it is
// not an agent-native state.
type SessionStatus string

const (
	// SessionActive marks a session whose instance is starting or running.
	SessionActive SessionStatus = "active"
	// SessionStopped marks a session the user explicitly stopped through the
	// platform.
	SessionStopped SessionStatus = "stopped"
	// SessionDisconnected marks a session whose instance stopped, failed or
	// vanished without an explicit session stop. The agent-native session may
	// still be resumable once a capable instance is running again.
	SessionDisconnected SessionStatus = "disconnected"
)

// Valid reports whether the status is one of the defined session states.
func (s SessionStatus) Valid() bool {
	switch s {
	case SessionActive, SessionStopped, SessionDisconnected:
		return true
	default:
		return false
	}
}

// Service errors. Handlers map them to HTTP status codes and callers test them
// with errors.Is.
var (
	// ErrUnsupportedCapability reports an operation the backend did not
	// declare. Unsupported controls must never be presented as available.
	ErrUnsupportedCapability = errors.New("sessions: backend does not support this operation")
	// ErrBackendFailed reports an adapter operation that failed. The wrapped
	// cause is the adapter's (redacted) error.
	ErrBackendFailed = errors.New("sessions: backend operation failed")
	// ErrInvalidSession reports a backend that returned a native session
	// reference inconsistent with the instance it was requested on.
	ErrInvalidSession = errors.New("sessions: invalid native session reference")
	// ErrInvalidRequest reports a malformed request body.
	ErrInvalidRequest = errors.New("sessions: invalid request")
	// ErrAgentDisabled reports an attempt to create a session on a backend the
	// platform has disabled. Existing sessions and instances stay usable.
	ErrAgentDisabled = errors.New("sessions: agent is disabled platform-wide")
	// ErrSessionNotFound reports an operation on a session that is not indexed
	// for the authorized project. It is the store's error, re-exported.
	ErrSessionNotFound = store.ErrNotFound
)

// turnSnapshotID identifies the synthetic turn frame a stream opens with. It is
// deliberately not a real turn id: the frame restates tracked state rather than
// reporting a boundary, so no consumer ever pairs it with a started/ended pair.
const turnSnapshotID = "stream-join"

// Session is the JSON-stable API representation of a session index entry. The
// embedded capabilities tell the workbench which controls the backend actually
// supports, so unsupported controls can be hidden.
type Session struct {
	ID              string              `json:"id"`
	ProjectID       uint                `json:"projectId"`
	Kind            SessionKind         `json:"kind"`
	Backend         agents.BackendID    `json:"backend"`
	InstanceID      string              `json:"instanceId"`
	WorktreeID      uint                `json:"worktreeId,omitempty"`
	NativeSessionID string              `json:"nativeSessionId"`
	Title           string              `json:"title,omitempty"`
	Model           string              `json:"model,omitempty"`
	Source          string              `json:"source,omitempty"`
	BotChannelID    uint                `json:"botChannelId,omitempty"`
	PermissionMode  string              `json:"permissionMode,omitempty"`
	ExecutionMode   string              `json:"executionMode,omitempty"`
	FormPolicy      string              `json:"formPolicy,omitempty"`
	Status          SessionStatus       `json:"status"`
	Turn            TurnState           `json:"turn"`
	Capabilities    agents.Capabilities `json:"capabilities"`
	CreatedAt       time.Time           `json:"createdAt"`
	UpdatedAt       time.Time           `json:"updatedAt"`
}

// RecentSessionItem is the JSON DTO returned by GET /api/sessions/recent.
type RecentSessionItem struct {
	Session
	ProjectName         string `json:"projectName"`
	PendingInteractions int    `json:"pendingInteractions"`
}

// RecentStoreRepository is an optional extension of StoreRepository supporting
// cross-project recent session queries.
type RecentStoreRepository interface {
	ListRecent(limit int, excludeIDs []string) ([]store.RecentSessionRow, error)
}

// CollabSessionInput describes a collaborative team session to index in agent_sessions.
type CollabSessionInput struct {
	ProjectID       uint
	GroupID         uint
	TaskID          uint
	WorktreeID      uint
	NativeSessionID string
	Title           string
	Model           string
}

// BackendCapabilities pairs a registered backend with its declared
// capabilities, for the workbench's capability-aware controls.
type BackendCapabilities struct {
	Backend      agents.BackendID    `json:"backend"`
	Capabilities agents.Capabilities `json:"capabilities"`
	// Enabled reports the platform-level enablement: a disabled backend cannot
	// be selected for new sessions. It is independent of per-project settings.
	Enabled bool `json:"enabled"`
	// Label is the backend's display name from the catalog; it falls back to
	// the raw id when the catalog does not describe the backend.
	Label string `json:"label"`
	// ShortName is an optional short logo identifier from the descriptor.
	ShortName string `json:"shortName,omitempty"`
	// IconURL is the API path of the backend's SVG logo. It is empty when the
	// descriptor declares no icon, and the workbench falls back to ShortName.
	IconURL string `json:"iconUrl,omitempty"`
	// Order is the catalog's presentation order.
	Order int `json:"order"`
	// Tone is an optional visual tone preference for backend tags in the UI.
	Tone string `json:"tone,omitempty"`
	// Color is an optional exact brand colour (#RRGGBB) for backend tags. It
	// takes precedence over Tone when present.
	Color string `json:"color,omitempty"`
}

// InstanceService is the subset of the instance lifecycle the session layer
// consumes. *instances.Service implements it; tests may substitute a fake.
type InstanceService interface {
	// Get returns the instance record with the given id.
	Get(instanceID string) (instances.Instance, error)
	// List returns a project's instances, so session reconciliation can index
	// them in one query instead of one Get per session row.
	List(projectID uint) ([]instances.Instance, error)
	// Start brings up a new instance of the backend in the project. It is the
	// session layer's auto-start path for creating a session on a backend with
	// no running instance.
	Start(ctx context.Context, projectID uint, backend agents.BackendID) (instances.Instance, error)
	// StartInWorktree brings up a new instance in one git worktree (0 = the
	// project's main checkout).
	StartInWorktree(ctx context.Context, projectID uint, worktreeID uint, backend agents.BackendID) (instances.Instance, error)
	// Subscribe returns the instance's normalized event stream.
	Subscribe(ctx context.Context, instanceID string) (<-chan agents.NormalizedEvent, error)
	// ReplaySince returns the instance's buffered events with Sequence past
	// the given one, oldest first, and whether the buffer covers the whole
	// gap. A false coverage answer means the requester must resynchronize
	// from history rather than trust a partial tail.
	ReplaySince(instanceID string, after uint64) ([]agents.NormalizedEvent, bool)
	// Stop terminates the instance (idempotently).
	Stop(ctx context.Context, instanceID string) (instances.Instance, error)
}

// StoreRepository defines the persistence contract for the session index.
// *store.Store satisfies it.
type StoreRepository interface {
	Create(row database.AgentSession) error
	GetByID(id string) (database.AgentSession, error)
	GetByNative(projectID uint, backend, nativeID string) (database.AgentSession, error)
	List(projectID uint) ([]database.AgentSession, error)
	ListPaged(projectID uint, limit, offset int) ([]database.AgentSession, int, error)
	ListPagedFiltered(projectID uint, limit, offset int, filter store.ListFilter) ([]database.AgentSession, int, error)
	Update(row database.AgentSession) error
	UpdateOnContinue(row database.AgentSession) error
	UpdateStatus(id, status string) error
	UpdateInstanceID(id, instanceID string) error
	UpdateNativeSessionID(id, nativeSessionID string) error
	UpdateModel(id, model string) error
	TouchUpdatedAt(id string, at time.Time) error
	TouchCollabByNative(nativeSessionID, title, status string, at time.Time) error
	Delete(id string) error
	DeleteBackendNatives(backend string, nativeIDs []string) ([]string, error)
}

// ProjectDirectoryResolver resolves the root directory of a project or worktree.
type ProjectDirectoryResolver interface {
	ResolveDirectory(projectID uint) (string, error)
	ResolveWorktreeDirectory(projectID uint, worktreeID uint) (string, error)
}

// Service manages the platform's session index and the operations built on the
// adapter registry.
type Service struct {
	store     StoreRepository
	registry  *agents.Registry
	instances InstanceService
	projects  ProjectDirectoryResolver
	newID     func() (string, error)
	now       func() time.Time
	// platformEnabled reports whether a backend may be used platform-wide. Nil
	// means every backend is enabled.
	platformEnabled func(agents.BackendID) bool

	// catalog describes the backends' display facts. Nil leaves the labels as
	// raw ids.
	catalog *agents.Catalog

	// turnTracker records the turn state of each native session.
	turnTracker *turns.Tracker

	// projection maintains high-SNR turn progress, in-flight message buffers,
	// and turn-level file change sets in memory.
	projection       *TurnProjection
	historyStore     HistoryMessageRepository
	recentStore      RecentStoreRepository
	historyRecorder  *HistoryRecorder
	workspaceChanges WorkspaceChangeInspector
	taskSessionIDsFn func() ([]string, error)
	onTurnExtract    func(projectID uint, sessionID, userText, assistantText string)

	// eventBus manages multiplexed client event streams.
	eventBus *EventBusManager

	eventsMgr *events.Manager

	reconcileInterval time.Duration
	dataDir           string
	userHomeFn        func() (string, error)
	stopReconcile     chan struct{}
	reconcileDone     chan struct{}
	closeOnce         sync.Once

	prewarmMu    sync.Mutex
	prewarmSlots map[prewarmSlotKey]prewarmDraftEntry
	prewarmByID  map[string]prewarmSlotKey
}

const defaultReconcileInterval = 3 * time.Second

// NewService builds the session service over the platform database, the
// adapter registry and the instance lifecycle service.
func NewService(db *gorm.DB, registry *agents.Registry, instanceService InstanceService, opts ...Option) *Service {
	return NewServiceWithStore(store.New(db), registry, instanceService, opts...)
}

// NewServiceWithStore builds the session service over a custom session index store.
func NewServiceWithStore(st StoreRepository, registry *agents.Registry, instanceService InstanceService, opts ...Option) *Service {
	s := &Service{
		store:             st,
		registry:          registry,
		instances:         instanceService,
		newID:             randomID,
		now:               func() time.Time { return time.Now().UTC() },
		turnTracker:       turns.NewTracker(instanceService),
		reconcileInterval: defaultReconcileInterval,
		prewarmSlots:      make(map[prewarmSlotKey]prewarmDraftEntry),
		prewarmByID:       make(map[string]prewarmSlotKey),
	}
	s.turnTracker.SetOnTurnEnded(func(backend agents.BackendID, nativeSessionID string, timestamp time.Time) {
		s.TouchInteraction(backend, nativeSessionID, timestamp)
		s.notifyTurnExtract(backend, nativeSessionID)
	})
	if hs, ok := st.(HistoryMessageRepository); ok {
		s.historyStore = hs
	}
	if rs, ok := st.(RecentStoreRepository); ok {
		s.recentStore = rs
	}
	s.historyRecorder = newHistoryRecorder(s)
	s.projection = newTurnProjection(s)
	s.eventBus = NewEventBusManager(s)
	for _, opt := range opts {
		opt(s)
	}
	if s.reconcileInterval > 0 {
		s.stopReconcile = make(chan struct{})
		s.reconcileDone = make(chan struct{})
		go s.runReconciler()
	}
	return s
}

// Option configures a Service.
type Option func(*Service)

// WithCatalog supplies the backend catalog that provides display labels,
// presentation order and service support for the backend list.
func WithCatalog(catalog *agents.Catalog) Option {
	return func(s *Service) {
		s.catalog = catalog
	}
}

// WithEventsManager wires the unified event bus manager into the session service.
func WithEventsManager(mgr *events.Manager) Option {
	return func(s *Service) {
		s.SetEventsManager(mgr)
	}
}

// WithWorkspaceChangeInspector wires an optional workspace change summary provider
// (implemented by projects.Service) for turn-level Git/file change detection.
func WithWorkspaceChangeInspector(fn WorkspaceChangeInspector) Option {
	return func(s *Service) {
		s.workspaceChanges = fn
	}
}

// WithTurnExtractHook registers a background callback invoked when a non-embedded
// backend settles a turn, allowing automatic memory extraction across all backends.
func WithTurnExtractHook(fn func(projectID uint, sessionID, userText, assistantText string)) Option {
	return func(s *Service) {
		s.onTurnExtract = fn
	}
}

// SetEventsManager attaches the platform-wide unified event manager to the session service.
func (s *Service) SetEventsManager(mgr *events.Manager) {
	s.eventsMgr = mgr
	if s.eventBus != nil {
		s.eventBus.eventsMgr = mgr
	}
}

type sessionSubscribeExtra struct {
	Detail string `json:"detail"`
}

// OnSubscribe implements events.ChannelHandler for the "sessions" channel.
func (s *Service) OnSubscribe(ctx context.Context, busID string, req events.SubscribeRequest) (any, error) {
	detailMode := detailSummary
	if len(req.Extra) > 0 {
		var extra sessionSubscribeExtra
		if err := json.Unmarshal(req.Extra, &extra); err == nil && extra.Detail == detailFull {
			detailMode = detailFull
		}
	}
	return s.eventBus.SubscribeSessionWithDetail(ctx, busID, req.ProjectID, req.TargetID, req.LastEventID, detailMode)
}

// OnUnsubscribe implements events.ChannelHandler for the "sessions" channel.
func (s *Service) OnUnsubscribe(ctx context.Context, busID string, channel string, targetID string) error {
	return s.eventBus.UnsubscribeSession(busID, targetID)
}

// WithPlatformEnabled supplies the platform-level agent enablement lookup. A
// nil lookup leaves every backend enabled (the zero-config default).
func WithPlatformEnabled(fn func(agents.BackendID) bool) Option {
	return func(s *Service) {
		if fn != nil {
			s.platformEnabled = fn
		}
	}
}

// WithReconcileInterval configures the background turn reconciliation interval.
// Non-positive disables the background worker.
func WithReconcileInterval(interval time.Duration) Option {
	return func(s *Service) {
		s.reconcileInterval = interval
	}
}

// WithDataDir supplies the platform data directory for discovering platform-level skills.
func WithDataDir(dir string) Option {
	return func(s *Service) {
		s.dataDir = dir
	}
}

// WithUserHomeFn overrides the user home directory resolver (for tests).
func WithUserHomeFn(fn func() (string, error)) Option {
	return func(s *Service) {
		s.userHomeFn = fn
	}
}

// WithProjectDirectoryResolver wires the project directory resolver for discovering
// project-level skills before or outside an active instance.
func WithProjectDirectoryResolver(resolver ProjectDirectoryResolver) Option {
	return func(s *Service) {
		s.projects = resolver
	}
}

// WithTaskSessionIDsProvider wires an optional lookup for task and collaborative
// child session IDs so cross-project recent listings can exclude them.
func WithTaskSessionIDsProvider(fn func() ([]string, error)) Option {
	return func(s *Service) {
		s.taskSessionIDsFn = fn
	}
}

// SetTaskSessionIDsProvider wires the task/child session ID lookup after construction.
func (s *Service) SetTaskSessionIDsProvider(fn func() ([]string, error)) {
	s.taskSessionIDsFn = fn
}

// agentDisabled reports whether the platform has disabled a backend.
func (s *Service) agentDisabled(backend agents.BackendID) bool {
	return s.platformEnabled != nil && !s.platformEnabled(backend)
}

// randomID returns a 128-bit random platform session identifier.
func randomID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

// Backends returns every registered backend with its declared capabilities.
func (s *Service) Backends() []BackendCapabilities {
	ids := s.registry.Backends()
	out := make([]BackendCapabilities, 0, len(ids))
	for _, id := range ids {
		entry := BackendCapabilities{Backend: id, Capabilities: s.capabilities(id), Enabled: !s.agentDisabled(id), Label: string(id)}
		if descriptor, known := s.catalog.Get(id); known {
			entry.Label = descriptor.Label
			entry.Order = descriptor.Order
			entry.Tone = descriptor.Tone
			entry.Color = descriptor.Color
			entry.ShortName = descriptor.ShortName
			if len(descriptor.Icon) > 0 {
				entry.IconURL = "/api/agent-backends/" + string(id) + "/icon"
			}
		}
		out = append(out, entry)
	}
	return out
}

// Diagnostics collects the startup diagnostics of every registered backend:
// executable presence, CLI/API version support and API reachability, plus
// each backend's capability declaration. One backend failing to report never
// prevents the others' reports (see agents.CollectDiagnostics).
func (s *Service) Diagnostics(ctx context.Context) []agents.BackendDiagnostics {
	return agents.CollectDiagnostics(ctx, s.registry)
}

// sessionFromModel maps the persistence model to the JSON-stable DTO, carrying
// the backend's declared capabilities.
func (s *Service) sessionFromModel(row database.AgentSession) Session {
	kind := SessionKind(row.Kind)
	if kind == "" {
		kind = SessionKindAgent
	}
	backend := agents.BackendID(row.Backend)
	turn := TurnState("idle")
	var caps agents.Capabilities
	if kind != SessionKindCollab {
		turn = s.turnTracker.Of(backend, row.NativeSessionID)
		caps = s.capabilities(backend)
	}
	return Session{
		ID:              row.ID,
		ProjectID:       row.ProjectID,
		Kind:            kind,
		Backend:         backend,
		InstanceID:      row.InstanceID,
		WorktreeID:      row.WorktreeID,
		NativeSessionID: row.NativeSessionID,
		Title:           row.Title,
		Model:           row.Model,
		Source:          row.Source,
		BotChannelID:    row.BotChannelID,
		PermissionMode:  row.PermissionMode,
		ExecutionMode:   row.ExecutionMode,
		FormPolicy:      row.FormPolicy,
		Status:          SessionStatus(row.Status),
		Turn:            turn,
		Capabilities:    caps,
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
	}
}

// loadScoped loads a session and enforces that it belongs to the project.
func (s *Service) loadScoped(projectID uint, sessionID string) (database.AgentSession, error) {
	row, err := s.store.GetByID(sessionID)
	if err != nil {
		return database.AgentSession{}, err
	}
	if row.ProjectID != projectID {
		return database.AgentSession{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
	}
	return row, nil
}

// scopedInstance loads an instance and enforces that it belongs to the project.
func (s *Service) scopedInstance(projectID uint, instanceID string) (instances.Instance, error) {
	inst, err := s.instances.Get(instanceID)
	if err != nil {
		return instances.Instance{}, err
	}
	if inst.ProjectID != projectID {
		return instances.Instance{}, fmt.Errorf("%w: %s", instances.ErrInstanceNotFound, instanceID)
	}
	return inst, nil
}

// adapter resolves a backend to its registered adapter.
func (s *Service) adapter(backend agents.BackendID) (agents.AgentAdapter, error) {
	adapter, ok := s.registry.Get(backend)
	if !ok {
		return nil, fmt.Errorf("%w: %q", instances.ErrUnknownBackend, backend)
	}
	return adapter, nil
}

// capabilities returns a backend's declared capabilities, or the zero value
// when the adapter does not report any.
func (s *Service) capabilities(backend agents.BackendID) agents.Capabilities {
	adapter, ok := s.registry.Get(backend)
	if !ok {
		return agents.Capabilities{}
	}
	return adapter.Capabilities()
}

// instanceRunnable reports whether an instance can accept session work.
func instanceRunnable(inst instances.Instance) bool {
	return inst.Status == agents.InstanceStarting || inst.Status == agents.InstanceRunning
}

// validateRef reports whether an adapter's native session reference is
// well-formed and consistent with the instance it was requested on.
func validateRef(ref *agents.SessionRef, inst instances.Instance) error {
	if ref == nil {
		return fmt.Errorf("%w: nil reference", ErrInvalidSession)
	}
	if err := ref.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSession, err)
	}
	if ref.InstanceID != inst.ID || ref.Backend != inst.Backend {
		return fmt.Errorf("%w: reference for %s/%s", ErrInvalidSession, ref.InstanceID, ref.Backend)
	}
	return nil
}

func (s *Service) notifyTurnExtract(backend agents.BackendID, nativeSessionID string) {
	if s.onTurnExtract == nil || !s.capabilities(backend).SessionHistory {
		return
	}
	if s.catalog != nil {
		if desc, ok := s.catalog.Get(backend); ok && desc.Embedded {
			// Embedded backends report turn completions directly with in-memory context.
			return
		}
	}
	row, err := s.store.GetByNative(0, string(backend), nativeSessionID)
	if err != nil || isCollabRow(row) {
		return
	}
	hook := s.onTurnExtract
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		hist, err := s.HistoryPage(ctx, row.ProjectID, row.ID, HistoryOptions{Limit: 1, IncludeImages: false})
		if err != nil || len(hist.Events) == 0 {
			return
		}
		var lastUser, lastAssistant string
		for _, ev := range hist.Events {
			if ev.Type != agents.EventMessage || ev.Message == nil {
				continue
			}
			txt := strings.TrimSpace(ev.Message.Text)
			if txt == "" {
				continue
			}
			switch ev.Message.Role {
			case "user":
				lastUser = txt
			case "assistant":
				lastAssistant = txt
			}
		}
		if lastUser != "" && lastAssistant != "" {
			hook(row.ProjectID, row.ID, lastUser, lastAssistant)
		}
	}()
}
