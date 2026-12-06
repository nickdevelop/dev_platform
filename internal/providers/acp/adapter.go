package acp

import (
	"context"
	"crypto/rand"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"

	"devplatform/internal/core/agents"
)

// Compile-time proof of platform contracts implemented by the generic ACP adapter.
var (
	_ agents.AgentAdapter        = (*Adapter)(nil)
	_ agents.PermissionReplier   = (*Adapter)(nil)
	_ agents.SessionTurnDetector = (*Adapter)(nil)
	_ agents.BackendCloser       = (*Adapter)(nil)
)

const (
	// PermissionModeConfirm asks the operator before executing sensitive tools.
	PermissionModeConfirm = "confirm"
	// PermissionModeAuto approves tool permissions automatically.
	PermissionModeAuto = "auto"

	defaultStartTimeout = 60 * time.Second
	defaultIdleTimeout  = 10 * time.Minute
	pendingSessionPrefix = "pending-"
)

// IsPendingSession reports whether sessionID is a placeholder allocated before
// the first turn binds the agent's native session identifier.
func IsPendingSession(sessionID string) bool {
	return strings.HasPrefix(sessionID, pendingSessionPrefix)
}

// SessionLaunchSpec describes the session context handed to provider hooks when
// launching or resuming an ACP stdio session child.
type SessionLaunchSpec struct {
	Directory         string
	Model             string
	PermissionMode    string
	NativeSessionID   string
	IsResume          bool
	AgentCapabilities *acpsdk.AgentCapabilities
}

// SessionOpenInfo reports session metadata returned by session/new or session/load.
type SessionOpenInfo struct {
	SessionID     string
	ConfigOptions []acpsdk.SessionConfigOption
	Modes         *acpsdk.SessionModeState
	Capabilities  acpsdk.AgentCapabilities
}

// SystemPromptSpec defines optional client-supplied system instructions for a session.
type SystemPromptSpec struct {
	Mode    acpsdk.SystemPromptMode
	Text    string
	Content []acpsdk.ContentBlock
}

func (s *SystemPromptSpec) toSDK() *acpsdk.SystemPrompt {
	if s == nil {
		return nil
	}
	blocks := s.Content
	if len(blocks) == 0 && s.Text != "" {
		blocks = []acpsdk.ContentBlock{acpsdk.TextBlock(s.Text)}
	}
	if len(blocks) == 0 {
		return nil
	}
	mode := s.Mode
	if mode == "" {
		mode = acpsdk.SystemPromptModeAppend
	}
	return &acpsdk.SystemPrompt{
		Mode:    mode,
		Content: blocks,
	}
}

// Options configures a generic ACP stdio AgentAdapter.
type Options struct {
	// Backend is the required BackendID stamped onto instances, sessions, and events.
	Backend agents.BackendID
	// Executable is the default binary name or path when ResolveExecutable returns empty.
	Executable string
	// ResolveExecutable resolves the current executable path (e.g. from settings).
	ResolveExecutable func() string
	// ClientName and ClientVersion identify the platform during ACP initialize.
	ClientName    string
	ClientVersion string
	// DefaultPermissionMode is used when neither session nor global setting specifies one.
	// Defaults to PermissionModeAuto when empty.
	DefaultPermissionMode string
	// ResolvePermissionMode returns the current global permission mode for this backend.
	ResolvePermissionMode func() string
	// Env overrides the default child process environment.
	Env []string
	// ResolveEnv optionally computes per-session environment variables.
	ResolveEnv func(ctx context.Context, spec SessionLaunchSpec) []string
	// IdleTimeout bounds how long an idle session child remains running.
	IdleTimeout time.Duration
	// StartTimeout bounds the ACP handshake when launching a session child.
	StartTimeout time.Duration
	// Now and NewID are deterministic testing seams.
	Now   func() time.Time
	NewID func() (string, error)

	// BuildArgs constructs CLI arguments for launching the ACP stdio process.
	BuildArgs func(spec SessionLaunchSpec) []string
	// PrepareWorkspace runs before spawning a session in directory (e.g. trust file update).
	PrepareWorkspace func(ctx context.Context, directory string) error
	// BuildMCPServers optionally supplies session-scoped MCP servers for session/new and session/load.
	BuildMCPServers func(ctx context.Context, spec SessionLaunchSpec) ([]acpsdk.McpServer, error)
	// BuildSystemPrompt optionally supplies session-scoped system instructions when supported.
	BuildSystemPrompt func(ctx context.Context, spec SessionLaunchSpec) (*SystemPromptSpec, error)
	// SupportsSystemPrompt overrides how InitializeResponse is checked for systemPrompt support.
	SupportsSystemPrompt func(initResp acpsdk.InitializeResponse) bool
	// ResolveACPModeID maps a platform permission mode to an ACP SessionModeId.
	ResolveACPModeID func(permissionMode string) string
	// SetModelHook overrides model selection RPC behavior.
	SetModelHook func(ctx context.Context, conn *acpsdk.Connection, sessionID, model string) error
	// OnSessionOpened receives configOptions/modes returned by session/new or session/load.
	OnSessionOpened func(ctx context.Context, info SessionOpenInfo)
	// NormalizeUpdateHook customizes standard ACP SessionUpdate normalization.
	NormalizeUpdateHook NormalizeUpdateHook
	// ListModelsHook implements ListModels when the provider supplies a catalog outside ACP.
	ListModelsHook func(ctx context.Context, directory string) ([]agents.ModelInfo, error)
	// CapabilitiesOverride adjusts the base ACP capabilities declared by this adapter.
	CapabilitiesOverride func(base agents.Capabilities) agents.Capabilities
}

// Adapter implements the platform agent contracts for any ACP-over-stdio backend.
type Adapter struct {
	options Options
	now     func() time.Time
	newID   func() (string, error)

	mu        sync.Mutex
	instances map[string]*instance
	sessions  map[sessionKey]*sessionState
}

type sessionKey struct {
	instanceID string
	sessionID  string
}

type sessionState struct {
	title          string
	model          string
	permissionMode string
}

// New constructs a generic ACP stdio adapter from options.
func New(options Options) *Adapter {
	now := options.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	newID := options.NewID
	if newID == nil {
		newID = newUUID
	}
	if options.IdleTimeout <= 0 {
		options.IdleTimeout = defaultIdleTimeout
	}
	if options.StartTimeout <= 0 {
		options.StartTimeout = defaultStartTimeout
	}
	if normalizePermissionMode(options.DefaultPermissionMode) == "" {
		options.DefaultPermissionMode = PermissionModeAuto
	}
	return &Adapter{
		options:   options,
		now:       now,
		newID:     newID,
		instances: make(map[string]*instance),
		sessions:  make(map[sessionKey]*sessionState),
	}
}

func (a *Adapter) execPath() string {
	if a.options.ResolveExecutable != nil {
		if path := strings.TrimSpace(a.options.ResolveExecutable()); path != "" {
			return path
		}
	}
	if path, err := exec.LookPath(a.options.Executable); err == nil {
		return path
	}
	return a.options.Executable
}

func (a *Adapter) effectivePermissionMode(turnMode, sessionMode string) string {
	if m := normalizePermissionMode(turnMode); m != "" {
		return m
	}
	if m := normalizePermissionMode(sessionMode); m != "" {
		return m
	}
	if a.options.ResolvePermissionMode != nil {
		if m := normalizePermissionMode(a.options.ResolvePermissionMode()); m != "" {
			return m
		}
	}
	if m := normalizePermissionMode(a.options.DefaultPermissionMode); m != "" {
		return m
	}
	return PermissionModeAuto
}

// Capabilities declares the standard features supported via ACP stdio, with optional provider overrides.
func (a *Adapter) Capabilities() agents.Capabilities {
	base := agents.Capabilities{
		Streaming:        true,
		SessionDiscovery: false,
		SessionContinue:  true,
		Stop:             true,
		ModelSelection:   a.options.ListModelsHook != nil,
		ToolCallEvents:   true,
		ToolConfirmation: true,
		Interrupt:        true,
	}
	if a.options.CapabilitiesOverride != nil {
		return a.options.CapabilitiesOverride(base)
	}
	return base
}

// Probe verifies that the configured ACP executable exists on PATH or at its configured path.
func (a *Adapter) Probe(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path := a.execPath()
	if _, err := exec.LookPath(path); err != nil {
		return fmt.Errorf("%s: binary %q not found: %w", a.options.Backend, path, err)
	}
	return nil
}

// StartInstance allocates an instance bound to directory.
func (a *Adapter) StartInstance(ctx context.Context, request agents.StartInstanceRequest) (*agents.Instance, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if request.Directory == "" {
		return nil, fmt.Errorf("%w: directory is empty", agents.ErrInvalidInstance)
	}
	if a.options.PrepareWorkspace != nil {
		_ = a.options.PrepareWorkspace(ctx, request.Directory)
	}

	id, err := a.newID()
	if err != nil {
		return nil, fmt.Errorf("%s: allocate instance id: %w", a.options.Backend, err)
	}

	inst := newInstance(a.options.Backend, id, request.Directory, a.now)
	a.mu.Lock()
	a.instances[id] = inst
	a.mu.Unlock()

	now := a.now()
	return &agents.Instance{
		ID:        id,
		Backend:   a.options.Backend,
		Directory: request.Directory,
		Status:    agents.InstanceRunning,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

// StopInstance stops an instance and closes all active ACP child processes under it.
func (a *Adapter) StopInstance(ctx context.Context, instanceID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	inst, ok := a.instances[instanceID]
	if ok {
		delete(a.instances, instanceID)
	}
	a.mu.Unlock()

	if !ok {
		return nil
	}
	inst.stop()
	return nil
}

// Close shuts down all running instances during platform shutdown.
func (a *Adapter) Close(ctx context.Context) error {
	a.mu.Lock()
	instances := make([]*instance, 0, len(a.instances))
	for id, inst := range a.instances {
		instances = append(instances, inst)
		delete(a.instances, id)
	}
	a.mu.Unlock()

	for _, inst := range instances {
		inst.stop()
	}
	return ctx.Err()
}

// ListSessions returns an empty list by default because ACP stdio discovery is session-tracked by the platform.
func (a *Adapter) ListSessions(ctx context.Context, instanceID string) ([]agents.SessionRef, error) {
	return []agents.SessionRef{}, nil
}

// ListModels delegates to ListModelsHook when configured.
func (a *Adapter) ListModels(ctx context.Context, directory string) ([]agents.ModelInfo, error) {
	if a.options.ListModelsHook == nil {
		return nil, fmt.Errorf("%s: model listing not supported", a.options.Backend)
	}
	return a.options.ListModelsHook(ctx, directory)
}

// CreateSession allocates a pending session reference lazily bound on the first turn.
func (a *Adapter) CreateSession(ctx context.Context, instanceID string, options agents.CreateSessionOptions) (*agents.SessionRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	inst, err := a.getInstance(instanceID)
	if err != nil {
		return nil, err
	}
	if err := inst.ensureRunning(); err != nil {
		return nil, err
	}
	if a.options.PrepareWorkspace != nil {
		_ = a.options.PrepareWorkspace(ctx, inst.directory)
	}

	id, err := a.newID()
	if err != nil {
		return nil, fmt.Errorf("%s: allocate session id: %w", a.options.Backend, err)
	}
	sessionID := pendingSessionPrefix + id

	a.mu.Lock()
	a.sessions[sessionKey{instanceID: instanceID, sessionID: sessionID}] = &sessionState{
		title:          options.Title,
		model:          options.Model,
		permissionMode: normalizePermissionMode(options.PermissionMode),
	}
	a.mu.Unlock()

	return &agents.SessionRef{
		InstanceID: instanceID,
		Backend:    a.options.Backend,
		SessionID:  sessionID,
		Title:      options.Title,
	}, nil
}

// ContinueSession re-attaches an existing session reference onto the instance.
func (a *Adapter) ContinueSession(ctx context.Context, ref agents.SessionRef) (*agents.SessionRef, error) {
	return a.adoptSession(ctx, ref)
}

// ResumeSession adopts an external session reference into the adapter's state.
func (a *Adapter) ResumeSession(ctx context.Context, ref agents.SessionRef) (*agents.SessionRef, error) {
	return a.adoptSession(ctx, ref)
}

func (a *Adapter) adoptSession(ctx context.Context, ref agents.SessionRef) (*agents.SessionRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := ref.Validate(); err != nil {
		return nil, err
	}
	inst, err := a.getInstance(ref.InstanceID)
	if err != nil {
		return nil, err
	}
	if err := inst.ensureRunning(); err != nil {
		return nil, err
	}
	if a.options.PrepareWorkspace != nil {
		_ = a.options.PrepareWorkspace(ctx, inst.directory)
	}

	a.mu.Lock()
	key := sessionKey{instanceID: ref.InstanceID, sessionID: ref.SessionID}
	state, ok := a.sessions[key]
	if !ok {
		state = &sessionState{title: ref.Title}
		a.sessions[key] = state
	}
	a.mu.Unlock()

	return &agents.SessionRef{
		InstanceID: ref.InstanceID,
		Backend:    a.options.Backend,
		SessionID:  ref.SessionID,
		Title:      state.title,
	}, nil
}

// SendMessage delivers one user turn to the session's ACP stdio process.
func (a *Adapter) SendMessage(ctx context.Context, ref agents.SessionRef, message agents.SendMessageRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ref.Validate(); err != nil {
		return err
	}
	inst, err := a.getInstance(ref.InstanceID)
	if err != nil {
		return err
	}
	if err := inst.ensureRunning(); err != nil {
		return err
	}
	if a.options.PrepareWorkspace != nil {
		_ = a.options.PrepareWorkspace(ctx, inst.directory)
	}

	a.mu.Lock()
	key := sessionKey{instanceID: ref.InstanceID, sessionID: ref.SessionID}
	state := a.sessions[key]
	if state == nil {
		state = &sessionState{}
		a.sessions[key] = state
	}
	model := message.Model
	if model == "" {
		model = state.model
	}
	if normalizedTurnMode := normalizePermissionMode(message.PermissionMode); normalizedTurnMode != "" {
		state.permissionMode = normalizedTurnMode
	}
	effectivePermMode := a.effectivePermissionMode(message.PermissionMode, state.permissionMode)
	a.mu.Unlock()

	sess := inst.getSession(inst.resolve(ref.SessionID))
	if sess == nil || sess.isClosed() {
		sess, err = a.openSession(inst, ref.SessionID, model, effectivePermMode, message.OnNativeSessionBound)
		if err != nil {
			return err
		}
	}

	return sess.sendTurn(message.Text, message.Model, normalizePermissionMode(message.PermissionMode), message.Images)
}

func (s *acpSession) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (a *Adapter) openSession(
	inst *instance,
	sessionID string,
	model string,
	permMode string,
	bind func(nativeSessionID string) error,
) (*acpSession, error) {
	inst.bindMu.Lock()
	defer inst.bindMu.Unlock()

	key := inst.resolve(sessionID)
	if existing := inst.getSession(key); existing != nil && !existing.isClosed() {
		return existing, nil
	}

	pending := IsPendingSession(key)
	resumeID := key
	if pending {
		resumeID = ""
	}

	sess := newACPSession(inst, resumeID, model, permMode, a.options.IdleTimeout, a.now, sessionHooks{
		clientName:           a.options.ClientName,
		clientVersion:        a.options.ClientVersion,
		buildArgs:            a.options.BuildArgs,
		prepareWorkspace:     a.options.PrepareWorkspace,
		buildMCPServers:      a.options.BuildMCPServers,
		buildSystemPrompt:    a.options.BuildSystemPrompt,
		supportsSystemPrompt: a.options.SupportsSystemPrompt,
		resolveACPModeID:     a.options.ResolveACPModeID,
		setModelHook:         a.options.SetModelHook,
		onSessionOpened:      a.options.OnSessionOpened,
		normalizeHook:        a.options.NormalizeUpdateHook,
	})

	startCtx, cancel := context.WithTimeout(inst.ctx, a.options.StartTimeout)
	env := a.options.Env
	if a.options.ResolveEnv != nil {
		env = a.options.ResolveEnv(startCtx, SessionLaunchSpec{
			Directory:       inst.directory,
			Model:           model,
			PermissionMode:  permMode,
			NativeSessionID: resumeID,
			IsResume:        !pending,
		})
	}
	err := sess.start(startCtx, a.execPath(), env, bind)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("%s: start child for session %q: %w", a.options.Backend, sessionID, err)
	}

	if !pending {
		inst.setSession(key, sess)
		return sess, nil
	}

	native := sess.sessionID
	if native == "" {
		_ = sess.close()
		return nil, fmt.Errorf("%s: start child for session %q: acp reported no session id", a.options.Backend, sessionID)
	}

	a.mu.Lock()
	pendingKey := sessionKey{instanceID: inst.id, sessionID: key}
	if state, ok := a.sessions[pendingKey]; ok {
		a.sessions[sessionKey{instanceID: inst.id, sessionID: native}] = state
		delete(a.sessions, pendingKey)
	}
	a.mu.Unlock()

	inst.setAlias(key, native)
	inst.setSession(native, sess)
	return sess, nil
}

// ListPermissions returns pending tool approvals for the session.
func (a *Adapter) ListPermissions(ctx context.Context, ref agents.SessionRef) ([]agents.PermissionRequest, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := ref.Validate(); err != nil {
		return nil, err
	}
	inst, err := a.getInstance(ref.InstanceID)
	if err != nil {
		return nil, err
	}
	sess := inst.getSession(inst.resolve(ref.SessionID))
	if sess == nil {
		return []agents.PermissionRequest{}, nil
	}
	return sess.listPermissions(), nil
}

// ReplyPermission answers a pending confirmation for the session.
func (a *Adapter) ReplyPermission(ctx context.Context, ref agents.SessionRef, requestID, decision, message string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ref.Validate(); err != nil {
		return err
	}
	inst, err := a.getInstance(ref.InstanceID)
	if err != nil {
		return err
	}
	sess := inst.getSession(inst.resolve(ref.SessionID))
	if sess == nil {
		return fmt.Errorf("%w: %s: no live session %q", agents.ErrReplyExpired, a.options.Backend, ref.SessionID)
	}
	return sess.replyPermission(requestID, decision)
}

// ListForms returns pending question forms (none in baseline ACP).
func (a *Adapter) ListForms(ctx context.Context, ref agents.SessionRef) ([]agents.FormInfo, error) {
	return []agents.FormInfo{}, nil
}

// ReplyForm answers a pending question form (no-op in baseline ACP).
func (a *Adapter) ReplyForm(ctx context.Context, ref agents.SessionRef, formID string, answer map[string]any) error {
	return nil
}

// Subscribe returns the normalized event channel for the instance.
func (a *Adapter) Subscribe(ctx context.Context, instanceID string) (<-chan agents.NormalizedEvent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	inst, err := a.getInstance(instanceID)
	if err != nil {
		return nil, err
	}

	sub := newSubscriber()
	if err := inst.addSubscriber(sub); err != nil {
		return nil, err
	}
	go sub.forward()
	go sub.watch(ctx, inst)
	return sub.out, nil
}

// Interrupt interrupts the running turn of a session via ACP session/cancel notification.
func (a *Adapter) Interrupt(ctx context.Context, ref agents.SessionRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ref.Validate(); err != nil {
		return err
	}
	inst, err := a.getInstance(ref.InstanceID)
	if err != nil {
		return err
	}
	sess := inst.getSession(inst.resolve(ref.SessionID))
	if sess == nil {
		return nil
	}
	return sess.interrupt(ctx)
}

// DetectTurn reports whether the native session is actively running a turn.
func (a *Adapter) DetectTurn(ctx context.Context, ref agents.SessionRef) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := ref.Validate(); err != nil {
		return false, err
	}
	if ref.Backend != a.options.Backend {
		return false, fmt.Errorf("%s: session backend %q does not match %q", a.options.Backend, ref.Backend, a.options.Backend)
	}
	inst, err := a.getInstance(ref.InstanceID)
	if err != nil {
		return false, err
	}
	sess := inst.getSession(inst.resolve(ref.SessionID))
	if sess == nil {
		return false, nil
	}
	return sess.isTurnRunning(), nil
}

func (a *Adapter) getInstance(id string) (*instance, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	inst, ok := a.instances[id]
	if !ok {
		return nil, fmt.Errorf("%s: unknown instance %q", a.options.Backend, id)
	}
	return inst, nil
}

func newUUID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		buf[0:4], buf[4:6], buf[6:8], buf[8:10], buf[10:16]), nil
}
