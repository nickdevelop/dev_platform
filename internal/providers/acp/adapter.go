package acp

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"

	"devplatform/internal/core/agents"
)

// Compile-time proof of platform contracts implemented by the generic ACP adapter.
var (
	_ agents.AgentAdapter         = (*Adapter)(nil)
	_ agents.HistoryReader        = (*Adapter)(nil)
	_ agents.PermissionReplier    = (*Adapter)(nil)
	_ agents.SessionTurnDetector  = (*Adapter)(nil)
	_ agents.SessionCommandLister = (*Adapter)(nil)
	_ agents.SessionPrewarmer     = (*Adapter)(nil)
	_ agents.BackendCloser        = (*Adapter)(nil)
	_ agents.MCPAutoInjector      = (*Adapter)(nil)
)

const (
	// PermissionModeConfirm asks the operator before executing sensitive tools.
	PermissionModeConfirm = "confirm"
	// PermissionModeAuto approves tool permissions automatically.
	PermissionModeAuto = "auto"

	defaultStartTimeout  = 60 * time.Second
	defaultIdleTimeout   = 10 * time.Minute
	pendingSessionPrefix = "pending-"
)

// IsPendingSession reports whether sessionID is a placeholder allocated before
// the first turn binds the agent's native session identifier.
func IsPendingSession(sessionID string) bool {
	return strings.HasPrefix(sessionID, pendingSessionPrefix)
}

// SessionLaunchSpec describes the session context handed to provider hooks when
// opening or resuming an ACP session on the shared host process.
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
	// SelfExecutable overrides os.Executable() when building the HTTP-to-stdio MCP bridge command.
	SelfExecutable string
	// WorkDir sets the working directory for the shared global ACP process.
	WorkDir string
	// ClientName and ClientVersion identify the platform during ACP initialize.
	ClientName    string
	ClientVersion string
	// DefaultPermissionMode is used when neither session nor global setting specifies one.
	// Defaults to PermissionModeAuto when empty.
	DefaultPermissionMode string
	// ResolvePermissionMode returns the current global permission mode for this backend.
	ResolvePermissionMode func() string
	// Env overrides the shared child process environment.
	Env []string
	// ResolveEnv optionally computes environment variables for the shared host launch.
	ResolveEnv func(ctx context.Context, spec SessionLaunchSpec) []string
	// IdleTimeout bounds how long the idle shared ACP process remains running.
	IdleTimeout time.Duration
	// ResolveIdleTimeout optionally resolves IdleTimeout dynamically.
	ResolveIdleTimeout func() time.Duration
	// StartTimeout bounds the ACP initialize handshake when launching the shared process.
	StartTimeout time.Duration
	// Now and NewID are deterministic testing seams.
	Now   func() time.Time
	NewID func() (string, error)

	// BuildArgs constructs CLI arguments for launching the shared ACP stdio process.
	BuildArgs func(spec SessionLaunchSpec) []string
	// PrepareWorkspace runs before opening a session in directory (e.g. trust file update).
	PrepareWorkspace func(ctx context.Context, directory string) error
	// BuildMCPServers optionally overrides session-scoped MCP servers for session/new and session/load.
	BuildMCPServers func(ctx context.Context, spec SessionLaunchSpec) ([]acpsdk.McpServer, error)
	// ResolveMCPGateway supplies the running platform's unified MCP gateway for automatic adaptive injection.
	ResolveMCPGateway func(ctx context.Context) (agents.MCPGatewayConfig, bool, error)
	// BuildSystemPrompt optionally supplies session-scoped system instructions when supported.
	BuildSystemPrompt func(ctx context.Context, spec SessionLaunchSpec) (*SystemPromptSpec, error)
	// SupportsSystemPrompt overrides how InitializeResponse is checked for systemPrompt support.
	SupportsSystemPrompt func(initResp acpsdk.InitializeResponse) bool
	// ResolveACPModeID maps a platform permission mode to an ACP SessionModeId.
	ResolveACPModeID func(permissionMode string) string
	// SetModelHook overrides model selection RPC behavior.
	SetModelHook func(context.Context, *acpsdk.Connection, string, string) error
	// OnSessionOpened receives configOptions/modes returned by session/new or session/load.
	OnSessionOpened func(ctx context.Context, info SessionOpenInfo)
	// NormalizeUpdateHook customizes standard ACP SessionUpdate normalization.
	NormalizeUpdateHook NormalizeUpdateHook
	// ListModelsHook implements ListModels when the provider supplies a custom catalog.
	// When nil and EnableACPModels is true, ListModels probes the shared ACP host's ConfigOptions.
	ListModelsHook func(ctx context.Context, directory string) ([]agents.ModelInfo, error)
	// InferModelProvider optionally overrides vendor/provider inference for ACP model IDs.
	InferModelProvider func(backend agents.BackendID, modelID string) string
	// EnableACPModels enables ListModels via ACP session/new ConfigOptions when ListModelsHook is nil.
	EnableACPModels bool
	// CapabilitiesOverride adjusts the base ACP capabilities declared by this adapter.
	CapabilitiesOverride func(base agents.Capabilities) agents.Capabilities
}

// Adapter implements the platform agent contracts for any ACP-over-stdio backend
// using a single shared global child process per backend.
type Adapter struct {
	options Options
	now     func() time.Time
	newID   func() (string, error)

	hostMu          sync.Mutex
	interactiveHost *sharedHost
	headlessHost    *sharedHost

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

func (a *Adapter) resolveIdleTimeout() time.Duration {
	if a.options.ResolveIdleTimeout != nil {
		if d := a.options.ResolveIdleTimeout(); d > 0 {
			return d
		}
	}
	return a.options.IdleTimeout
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

// MCPAutoInjected reports that ACP backends automatically inject the platform
// MCP gateway per session via session/new and session/load.
func (a *Adapter) MCPAutoInjected() bool {
	return a.options.ResolveMCPGateway != nil || a.options.BuildMCPServers != nil
}

// Capabilities declares the standard features supported via ACP stdio, with optional provider overrides.
func (a *Adapter) Capabilities() agents.Capabilities {
	base := agents.Capabilities{
		Streaming:        true,
		SessionHistory:   true,
		SessionDiscovery: false,
		SessionContinue:  true,
		Stop:             true,
		ModelSelection:   a.options.ListModelsHook != nil || a.options.EnableACPModels,
		ToolCallEvents:   true,
		ToolConfirmation: true,
		Interrupt:        true,
		SessionPrewarm:   true,
		SessionReference: a.options.ResolveMCPGateway != nil,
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

func (a *Adapter) probeWorkDir(fallback string) string {
	if strings.TrimSpace(fallback) != "" {
		return fallback
	}
	if strings.TrimSpace(a.options.WorkDir) != "" {
		return a.options.WorkDir
	}
	return os.TempDir()
}

func (a *Adapter) ensureHost(ctx context.Context, fallbackDir string, interactive bool) (*sharedHost, error) {
	a.hostMu.Lock()
	defer a.hostMu.Unlock()

	if interactive {
		if a.interactiveHost != nil && !a.interactiveHost.isClosed() {
			return a.interactiveHost, nil
		}
	} else {
		if a.headlessHost != nil && !a.headlessHost.isClosed() {
			return a.headlessHost, nil
		}
	}

	workDir := a.probeWorkDir(fallbackDir)
	host := newSharedHost(hostHooks{
		backend:            a.options.Backend,
		clientName:         a.options.ClientName,
		clientVersion:      a.options.ClientVersion,
		enableElicitation:  interactive,
		buildArgs:          a.options.BuildArgs,
		resolveIdleTimeout: a.resolveIdleTimeout,
		now:                a.now,
	})

	startCtx, cancel := context.WithTimeout(ctx, a.options.StartTimeout)
	defer cancel()

	env := a.options.Env
	if a.options.ResolveEnv != nil {
		env = a.options.ResolveEnv(startCtx, SessionLaunchSpec{Directory: workDir})
	}
	if err := host.start(startCtx, a.execPath(), workDir, env); err != nil {
		return nil, err
	}
	if interactive {
		a.interactiveHost = host
	} else {
		a.headlessHost = host
	}
	return host, nil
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

// StopInstance stops an instance and closes its sessions on the shared ACP host.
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

// Close shuts down all running instances and the shared ACP host during platform shutdown.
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

	a.hostMu.Lock()
	interactiveHost := a.interactiveHost
	headlessHost := a.headlessHost
	a.interactiveHost = nil
	a.headlessHost = nil
	a.hostMu.Unlock()

	if interactiveHost != nil {
		interactiveHost.closeAndWait()
	}
	if headlessHost != nil {
		headlessHost.closeAndWait()
	}
	return ctx.Err()
}

// ListSessions returns an empty list by default because ACP stdio discovery is session-tracked by the platform.
func (a *Adapter) ListSessions(ctx context.Context, instanceID string) ([]agents.SessionRef, error) {
	return []agents.SessionRef{}, nil
}

// ListModels delegates to ListModelsHook when configured, or probes ACP session/new ConfigOptions when EnableACPModels is true.
func (a *Adapter) ListModels(ctx context.Context, directory string) ([]agents.ModelInfo, error) {
	if a.options.ListModelsHook != nil {
		return a.options.ListModelsHook(ctx, directory)
	}
	if !a.options.EnableACPModels {
		return nil, fmt.Errorf("%s: model listing not supported", a.options.Backend)
	}
	return a.ListModelsViaACP(ctx, directory)
}

// ListModelsViaACP opens a temporary probe session on the shared ACP host to extract
// model and thought_level variant definitions directly from ConfigOptions.
func (a *Adapter) ListModelsViaACP(ctx context.Context, directory string) ([]agents.ModelInfo, error) {
	dir := a.probeWorkDir(directory)
	if a.options.PrepareWorkspace != nil {
		_ = a.options.PrepareWorkspace(ctx, dir)
	}

	host, err := a.ensureHost(ctx, dir, false)
	if err != nil {
		return nil, err
	}
	host.beginOp()
	defer host.endOp()

	conn := host.connection()
	if conn == nil {
		return nil, ErrSessionClosed
	}

	probeCtx, cancel := context.WithTimeout(ctx, a.options.StartTimeout)
	defer cancel()

	newRes, err := acpsdk.SendRequest[acpsdk.NewSessionResponse](conn, probeCtx, acpsdk.AgentMethodSessionNew, acpsdk.NewSessionRequest{
		Cwd:        dir,
		McpServers: []acpsdk.McpServer{},
	})
	if err != nil {
		return nil, fmt.Errorf("%s: probe acp models: %w", a.options.Backend, err)
	}

	initCaps := host.initCaps()
	if initCaps.SessionCapabilities.Close != nil && newRes.SessionId != "" {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, _ = acpsdk.SendRequest[acpsdk.CloseSessionResponse](conn, closeCtx, acpsdk.AgentMethodSessionClose, acpsdk.CloseSessionRequest{
			SessionId: newRes.SessionId,
		})
		closeCancel()
	}

	return ExtractModelsFromConfigOptions(a.options.Backend, initCaps, newRes.ConfigOptions, a.options.InferModelProvider), nil
}

// PrewarmSession opens a reusable ACP draft session before the first turn so
// the UI can inspect live models (with thought_level variants) and native slash commands.
func (a *Adapter) PrewarmSession(ctx context.Context, instanceID string, options agents.PrewarmSessionOptions) (*agents.PrewarmSessionResult, error) {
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

	host, err := a.ensureHost(inst.ctx, inst.directory, true)
	if err != nil {
		return nil, fmt.Errorf("%s: prewarm start host: %w", a.options.Backend, err)
	}

	permMode := a.effectivePermissionMode(options.PermissionMode, "")
	sess := newACPSession(inst, host, "", "", permMode, a.now, sessionHooks{
		buildMCPServers:      a.options.BuildMCPServers,
		resolveMCPGateway:    a.options.ResolveMCPGateway,
		selfExecutable:       a.options.SelfExecutable,
		buildSystemPrompt:    a.options.BuildSystemPrompt,
		supportsSystemPrompt: a.options.SupportsSystemPrompt,
		resolveACPModeID:     a.options.ResolveACPModeID,
		setModelHook:         a.options.SetModelHook,
		onSessionOpened:      a.options.OnSessionOpened,
		normalizeHook:        a.options.NormalizeUpdateHook,
	})

	openCtx, cancel := context.WithTimeout(ctx, a.options.StartTimeout)
	defer cancel()
	if err := sess.openOnHost(openCtx, nil); err != nil {
		return nil, fmt.Errorf("%s: prewarm session: %w", a.options.Backend, err)
	}
	if sess.sessionID == "" {
		_ = sess.close()
		return nil, fmt.Errorf("%s: prewarm session: acp reported no session id", a.options.Backend)
	}

	id, err := a.newID()
	if err != nil {
		_ = sess.close()
		return nil, fmt.Errorf("%s: allocate draft id: %w", a.options.Backend, err)
	}
	draftID := "draft-" + id
	inst.setDraft(draftID, sess)

	cmds := sess.waitCommands(ctx, 250*time.Millisecond)
	cfgOpts := sess.configOptionsSnapshot()
	models := ExtractModelsFromConfigOptions(a.options.Backend, host.initCaps(), cfgOpts, a.options.InferModelProvider)
	defaultModel := ExtractDefaultModelFromConfigOptions(cfgOpts)

	return &agents.PrewarmSessionResult{
		DraftID:         draftID,
		NativeSessionID: sess.sessionID,
		Models:          models,
		Commands:        cmds,
		DefaultModel:    defaultModel,
	}, nil
}

// DiscardPrewarmSession releases an unused draft session and closes it on the ACP host.
func (a *Adapter) DiscardPrewarmSession(ctx context.Context, instanceID string, draftID string) error {
	if strings.TrimSpace(draftID) == "" {
		return nil
	}
	inst, err := a.getInstance(instanceID)
	if err != nil {
		return nil
	}
	draft := inst.takeDraft(draftID)
	if draft != nil {
		return draft.close()
	}
	return nil
}

// ListSessionCommands returns the native ACP slash commands advertised via
// available_commands_update for the session. If a historical session has not
// yet been loaded into the shared ACP host, it loads it on demand via
// session/load so real commands become available.
func (a *Adapter) ListSessionCommands(ctx context.Context, ref agents.SessionRef) ([]agents.PlatformCommand, error) {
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
	key := inst.resolve(ref.SessionID)
	if IsPendingSession(key) {
		return []agents.PlatformCommand{}, nil
	}
	sess := inst.getSession(key)
	if sess == nil || sess.isClosed() {
		host, err := a.ensureHost(inst.ctx, inst.directory, false)
		if err != nil {
			return nil, err
		}
		if !host.initCaps().LoadSession {
			return []agents.PlatformCommand{}, nil
		}
		a.mu.Lock()
		state := a.sessions[sessionKey{instanceID: ref.InstanceID, sessionID: ref.SessionID}]
		var model, sessMode string
		if state != nil {
			model = state.model
			sessMode = state.permissionMode
		}
		a.mu.Unlock()
		effectivePermMode := a.effectivePermissionMode("", sessMode)
		sess, err = a.openSession(ctx, inst, ref.SessionID, model, effectivePermMode, false, nil)
		if err != nil {
			return nil, err
		}
	}
	return sess.waitCommands(ctx, 250*time.Millisecond), nil
}

// ListHistory reads or reloads a session's transcript via ACP session/load
// replay notifications, returning settled normalized events sliced by PageHistory.
func (a *Adapter) ListHistory(ctx context.Context, request agents.ListHistoryRequest) (agents.HistoryResult, error) {
	if err := ctx.Err(); err != nil {
		return agents.HistoryResult{}, err
	}
	if strings.TrimSpace(request.SessionID) == "" {
		return agents.HistoryResult{}, fmt.Errorf("%s: session id is required", a.options.Backend)
	}
	if IsPendingSession(request.SessionID) {
		return agents.HistoryResult{Events: []agents.NormalizedEvent{}}, nil
	}

	var events []agents.NormalizedEvent
	var err error
	if inst := a.findInstanceByDir(request.Directory); inst != nil && inst.ensureRunning() == nil {
		events, err = a.loadHistoryWithInstance(ctx, inst, request.SessionID)
	} else {
		events, err = a.replayHistoryStandalone(ctx, request.Directory, request.SessionID)
	}
	if err != nil {
		return agents.HistoryResult{}, err
	}
	return agents.PageHistory(events, request.Limit, request.Before)
}

func (a *Adapter) findInstanceByDir(directory string) *instance {
	cleanDir := strings.TrimSpace(directory)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, inst := range a.instances {
		if inst.ensureRunning() == nil && (cleanDir == "" || inst.directory == cleanDir) {
			return inst
		}
	}
	return nil
}

func (a *Adapter) loadHistoryWithInstance(ctx context.Context, inst *instance, sessionID string) ([]agents.NormalizedEvent, error) {
	key := inst.resolve(sessionID)
	sess := inst.getSession(key)
	if sess != nil && !sess.isClosed() {
		if initial, ok := sess.takeInitialReplay(); ok {
			return initial, nil
		}
		return sess.reloadHistory(ctx)
	}

	host, err := a.ensureHost(inst.ctx, inst.directory, false)
	if err != nil {
		return nil, err
	}
	if !host.initCaps().LoadSession {
		return nil, fmt.Errorf("%s: acp agent does not support session/load", a.options.Backend)
	}
	a.mu.Lock()
	state := a.sessions[sessionKey{instanceID: inst.id, sessionID: sessionID}]
	var model, sessMode string
	if state != nil {
		model = state.model
		sessMode = state.permissionMode
	}
	a.mu.Unlock()
	effectivePermMode := a.effectivePermissionMode("", sessMode)
	sess, err = a.openSession(ctx, inst, sessionID, model, effectivePermMode, false, nil)
	if err != nil {
		return nil, err
	}
	if initial, ok := sess.takeInitialReplay(); ok {
		return initial, nil
	}
	return []agents.NormalizedEvent{}, nil
}

func (a *Adapter) replayHistoryStandalone(ctx context.Context, directory, sessionID string) ([]agents.NormalizedEvent, error) {
	dir := a.probeWorkDir(directory)
	if a.options.PrepareWorkspace != nil {
		_ = a.options.PrepareWorkspace(ctx, dir)
	}
	host, err := a.ensureHost(ctx, dir, false)
	if err != nil {
		return nil, err
	}
	if !host.initCaps().LoadSession {
		return nil, fmt.Errorf("%s: acp agent does not support session/load", a.options.Backend)
	}

	tempInst := newInstance(a.options.Backend, "acp-history", dir, a.now)
	defer tempInst.stop()

	sess := newACPSession(tempInst, host, sessionID, "", "", a.now, sessionHooks{
		buildMCPServers:      a.options.BuildMCPServers,
		resolveMCPGateway:    a.options.ResolveMCPGateway,
		selfExecutable:       a.options.SelfExecutable,
		buildSystemPrompt:    a.options.BuildSystemPrompt,
		supportsSystemPrompt: a.options.SupportsSystemPrompt,
		normalizeHook:        a.options.NormalizeUpdateHook,
	})
	openCtx, cancel := context.WithTimeout(ctx, a.options.StartTimeout)
	defer cancel()

	if err := sess.openOnHost(openCtx, nil); err != nil {
		return nil, err
	}
	events, _ := sess.takeInitialReplay()
	_ = sess.close()
	return events, nil
}

// CreateSession promotes a prewarmed draft when DraftID is provided and live,
// or allocates a pending session reference lazily bound on the first turn.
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

	if draftID := strings.TrimSpace(options.DraftID); draftID != "" {
		if draft := inst.takeDraft(draftID); draft != nil && !draft.isClosed() && draft.sessionID != "" {
			permMode := normalizePermissionMode(options.PermissionMode)
			draft.configureSelection(ctx, options.Model, permMode)
			inst.setSession(draft.sessionID, draft)
			a.mu.Lock()
			a.sessions[sessionKey{instanceID: instanceID, sessionID: draft.sessionID}] = &sessionState{
				title:          options.Title,
				model:          options.Model,
				permissionMode: permMode,
			}
			a.mu.Unlock()
			return &agents.SessionRef{
				InstanceID: instanceID,
				Backend:    a.options.Backend,
				SessionID:  draft.sessionID,
				Title:      options.Title,
			}, nil
		}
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

// SendMessage delivers one user turn to the session on the shared ACP host.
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
		interactive := strings.TrimSpace(message.FormPolicy) == agents.FormPolicyInteractive
		sess, err = a.openSession(ctx, inst, ref.SessionID, model, effectivePermMode, interactive, message.OnNativeSessionBound)
		if err != nil {
			return err
		}
	}

	return sess.sendTurn(message.Text, message.Model, normalizePermissionMode(message.PermissionMode), message.Images)
}

func (a *Adapter) openSession(
	ctx context.Context,
	inst *instance,
	sessionID string,
	model string,
	permMode string,
	interactive bool,
	bind func(nativeSessionID string) error,
) (*acpSession, error) {
	inst.bindMu.Lock()
	defer inst.bindMu.Unlock()

	key := inst.resolve(sessionID)
	if existing := inst.getSession(key); existing != nil && !existing.isClosed() {
		return existing, nil
	}

	host, err := a.ensureHost(inst.ctx, inst.directory, interactive)
	if err != nil {
		return nil, fmt.Errorf("%s: start child for session %q: %w", a.options.Backend, sessionID, err)
	}

	pending := IsPendingSession(key)
	resumeID := key
	if pending {
		resumeID = ""
	}

	sess := newACPSession(inst, host, resumeID, model, permMode, a.now, sessionHooks{
		buildMCPServers:      a.options.BuildMCPServers,
		resolveMCPGateway:    a.options.ResolveMCPGateway,
		selfExecutable:       a.options.SelfExecutable,
		buildSystemPrompt:    a.options.BuildSystemPrompt,
		supportsSystemPrompt: a.options.SupportsSystemPrompt,
		resolveACPModeID:     a.options.ResolveACPModeID,
		setModelHook:         a.options.SetModelHook,
		onSessionOpened:      a.options.OnSessionOpened,
		normalizeHook:        a.options.NormalizeUpdateHook,
	})

	openCtx, cancel := context.WithTimeout(ctx, a.options.StartTimeout)
	defer cancel()

	if err := sess.openOnHost(openCtx, bind); err != nil {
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

// ListForms returns pending question forms for the session.
func (a *Adapter) ListForms(ctx context.Context, ref agents.SessionRef) ([]agents.FormInfo, error) {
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
		return []agents.FormInfo{}, nil
	}
	return sess.listForms(), nil
}

// ReplyForm answers or cancels a pending question form.
func (a *Adapter) ReplyForm(ctx context.Context, ref agents.SessionRef, formID string, answer map[string]any, action string) error {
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
	return sess.replyForm(formID, answer, action)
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
