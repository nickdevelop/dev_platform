package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"

	"devplatform/internal/core/agents"
)

var (
	// ErrSessionClosed indicates the underlying ACP session or shared host is closed.
	ErrSessionClosed = errors.New("acp: session process closed")
	// ErrTurnInProgress indicates a prompt turn is already running for this session.
	ErrTurnInProgress = errors.New("acp: turn already in progress")
)

type pendingPermission struct {
	id          string
	permRequest agents.PermissionRequest
	replyCh     chan string
}

type formReply struct {
	action  string
	content map[string]acpsdk.ElicitationContentValue
}

type pendingForm struct {
	id      string
	info    agents.FormInfo
	schema  acpsdk.ElicitationSchema
	replyCh chan formReply
}

type sessionHooks struct {
	buildMCPServers      func(context.Context, SessionLaunchSpec) ([]acpsdk.McpServer, error)
	resolveMCPGateway    func(context.Context) (agents.MCPGatewayConfig, bool, error)
	selfExecutable       string
	buildSystemPrompt    func(context.Context, SessionLaunchSpec) (*SystemPromptSpec, error)
	supportsSystemPrompt func(acpsdk.InitializeResponse) bool
	resolveACPModeID     func(string) string
	setModelHook         func(context.Context, *acpsdk.Connection, string, string) error
	onSessionOpened      func(context.Context, SessionOpenInfo)
	normalizeHook        NormalizeUpdateHook
}

// acpSession manages one logical ACP conversation multiplexed onto a sharedHost.
type acpSession struct {
	inst           *instance
	host           *sharedHost
	sessionID      string
	model          string
	permissionMode string
	now            func() time.Time
	hooks          sessionHooks

	mu                   sync.Mutex
	normalizer           *EventNormalizer
	turnRunning          bool
	promptDispatched     bool
	turnCancel           context.CancelFunc
	closed               bool
	done                 chan struct{}
	doneOnce             sync.Once
	modelConfigID        acpsdk.SessionConfigId
	thoughtLevelConfigID acpsdk.SessionConfigId
	activeACPModeID      string
	suppressUpdates      atomic.Bool
	permSeq              atomic.Uint64
	permMu               sync.Mutex
	pendingPerms         map[string]*pendingPermission
	formSeq              atomic.Uint64
	formMu               sync.Mutex
	pendingForms         map[string]*pendingForm
	cmdMu                sync.Mutex
	commands             []agents.PlatformCommand
	commandsReady        chan struct{}
	commandsReadyOnce    sync.Once
	lastConfigOptions    []acpsdk.SessionConfigOption
	replayMu             sync.Mutex
	replayCollector      *ReplayCollector
	initialReplay        []agents.NormalizedEvent
	hasInitialReplay     bool
}

func newACPSession(
	inst *instance,
	host *sharedHost,
	sessionID string,
	model string,
	permissionMode string,
	now func() time.Time,
	hooks sessionHooks,
) *acpSession {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	norm := NewEventNormalizer(inst.backend, inst.id, sessionID, now, hooks.normalizeHook)
	norm.SetModel(model)
	return &acpSession{
		inst:           inst,
		host:           host,
		sessionID:      sessionID,
		model:          model,
		permissionMode: permissionMode,
		now:            now,
		hooks:          hooks,
		normalizer:     norm,
		done:           make(chan struct{}),
		pendingPerms:   make(map[string]*pendingPermission),
		pendingForms:   make(map[string]*pendingForm),
		commandsReady:  make(chan struct{}),
	}
}

func (s *acpSession) setCommands(cmds []agents.PlatformCommand) {
	s.cmdMu.Lock()
	copied := make([]agents.PlatformCommand, len(cmds))
	copy(copied, cmds)
	s.commands = copied
	s.cmdMu.Unlock()
	s.commandsReadyOnce.Do(func() { close(s.commandsReady) })
}

func (s *acpSession) getCommands() []agents.PlatformCommand {
	s.cmdMu.Lock()
	defer s.cmdMu.Unlock()
	if len(s.commands) == 0 {
		return []agents.PlatformCommand{}
	}
	out := make([]agents.PlatformCommand, len(s.commands))
	copy(out, s.commands)
	return out
}

func (s *acpSession) waitCommands(ctx context.Context, maxWait time.Duration) []agents.PlatformCommand {
	if maxWait > 0 {
		timer := time.NewTimer(maxWait)
		defer timer.Stop()
		select {
		case <-s.commandsReady:
		case <-timer.C:
		case <-ctx.Done():
		}
	}
	return s.getCommands()
}

func (s *acpSession) configOptionsSnapshot() []acpsdk.SessionConfigOption {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]acpsdk.SessionConfigOption, len(s.lastConfigOptions))
	copy(out, s.lastConfigOptions)
	return out
}

func (s *acpSession) setReplayCollector(c *ReplayCollector) {
	s.replayMu.Lock()
	s.replayCollector = c
	s.replayMu.Unlock()
}

func (s *acpSession) activeReplayCollector() *ReplayCollector {
	s.replayMu.Lock()
	c := s.replayCollector
	s.replayMu.Unlock()
	return c
}

func (s *acpSession) takeInitialReplay() ([]agents.NormalizedEvent, bool) {
	s.replayMu.Lock()
	defer s.replayMu.Unlock()
	if !s.hasInitialReplay {
		return nil, false
	}
	s.hasInitialReplay = false
	out := s.initialReplay
	s.initialReplay = nil
	return out, true
}

func (s *acpSession) configureSelection(ctx context.Context, model, permMode string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.host == nil || s.host.isClosed() {
		return
	}
	conn := s.host.connection()
	if conn == nil {
		return
	}
	if model != "" && model != s.model {
		s.model = model
		s.normalizer.SetModel(model)
		_ = s.applyModelLocked(ctx, model)
	}
	if permMode != "" && permMode != s.permissionMode {
		s.permissionMode = permMode
		if modeID := s.mappedACPModeID(permMode); modeID != "" && modeID != s.activeACPModeID {
			s.activeACPModeID = modeID
			_, _ = acpsdk.SendRequest[acpsdk.SetSessionModeResponse](conn, ctx, acpsdk.AgentMethodSessionSetMode, acpsdk.SetSessionModeRequest{
				SessionId: acpsdk.SessionId(s.sessionID),
				ModeId:    acpsdk.SessionModeId(modeID),
			})
		}
	}
}

func (s *acpSession) openOnHost(ctx context.Context, onBound func(string) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrSessionClosed
	}
	if s.host == nil || s.host.isClosed() {
		return ErrSessionClosed
	}

	s.host.beginOp()
	defer s.host.endOp()

	conn := s.host.connection()
	if conn == nil {
		return ErrSessionClosed
	}
	initRes := s.host.initResponse()
	initCaps := initRes.AgentCapabilities

	spec := SessionLaunchSpec{
		Directory:         s.inst.directory,
		Model:             s.model,
		PermissionMode:    s.permissionMode,
		NativeSessionID:   s.sessionID,
		IsResume:          s.sessionID != "",
		AgentCapabilities: &initCaps,
	}

	mcpServers, sysPrompt, err := s.prepareOpenInputs(ctx, initRes, spec)
	if err != nil {
		return err
	}

	var configOptions []acpsdk.SessionConfigOption
	var modes *acpsdk.SessionModeState

	if s.sessionID == "" {
		newRes, err := acpsdk.SendRequest[acpsdk.NewSessionResponse](conn, ctx, acpsdk.AgentMethodSessionNew, acpsdk.NewSessionRequest{
			Cwd:          s.inst.directory,
			McpServers:   mcpServers,
			SystemPrompt: sysPrompt,
		})
		if err != nil {
			return fmt.Errorf("%s: new acp session: %w", s.inst.backend, err)
		}
		configOptions = newRes.ConfigOptions
		modes = newRes.Modes
		if newRes.SessionId != "" {
			s.sessionID = string(newRes.SessionId)
			s.normalizer.SetSessionID(s.sessionID)
			s.host.registerSession(s.sessionID, s)
			if onBound != nil {
				if err := onBound(s.sessionID); err != nil {
					s.host.unregisterSession(s.sessionID, s)
					s.sendCloseBestEffort(s.sessionID)
					s.closeLocalLocked()
					return err
				}
			}
		}
	} else {
		// Capture historical replay notifications during session/load while
		// suppressing live subscriber emissions so history does not duplicate
		// into the real-time stream.
		collector := NewReplayCollector(s.inst.backend, s.inst.id, s.sessionID, s.now)
		s.setReplayCollector(collector)
		s.suppressUpdates.Store(true)
		s.host.registerSession(s.sessionID, s)
		loadRes, err := acpsdk.SendRequest[acpsdk.LoadSessionResponse](conn, ctx, acpsdk.AgentMethodSessionLoad, acpsdk.LoadSessionRequest{
			SessionId:    acpsdk.SessionId(s.sessionID),
			Cwd:          s.inst.directory,
			McpServers:   mcpServers,
			SystemPrompt: sysPrompt,
		})
		s.suppressUpdates.Store(false)
		s.setReplayCollector(nil)
		if err != nil {
			s.host.unregisterSession(s.sessionID, s)
			return fmt.Errorf("%s: load acp session: %w", s.inst.backend, err)
		}
		replayed := collector.Finish()
		s.replayMu.Lock()
		s.initialReplay = replayed
		s.hasInitialReplay = true
		s.replayMu.Unlock()
		configOptions = loadRes.ConfigOptions
		modes = loadRes.Modes
	}

	s.lastConfigOptions = configOptions
	s.modelConfigID = findModelConfigID(configOptions)
	s.thoughtLevelConfigID = findThoughtLevelConfigID(configOptions)
	if s.hooks.onSessionOpened != nil {
		s.hooks.onSessionOpened(ctx, SessionOpenInfo{
			SessionID:     s.sessionID,
			ConfigOptions: configOptions,
			Modes:         modes,
			Capabilities:  initCaps,
		})
	}

	if s.model != "" {
		_ = s.applyModelLocked(ctx, s.model)
	}

	if modeID := s.mappedACPModeID(s.permissionMode); modeID != "" {
		if modes != nil && modes.CurrentModeId == acpsdk.SessionModeId(modeID) {
			s.activeACPModeID = modeID
		} else {
			s.activeACPModeID = modeID
			_, _ = acpsdk.SendRequest[acpsdk.SetSessionModeResponse](conn, ctx, acpsdk.AgentMethodSessionSetMode, acpsdk.SetSessionModeRequest{
				SessionId: acpsdk.SessionId(s.sessionID),
				ModeId:    acpsdk.SessionModeId(modeID),
			})
		}
	}

	s.inst.broadcast(agents.NormalizedEvent{
		InstanceID: s.inst.id,
		SessionID:  s.sessionID,
		Backend:    s.inst.backend,
		Timestamp:  s.now(),
		Type:       agents.EventLifecycle,
		Lifecycle: &agents.LifecycleEvent{
			State:  "initialized",
			Detail: fmt.Sprintf("%s acp session initialized", s.inst.backend),
		},
	})

	return nil
}

func (s *acpSession) prepareOpenInputs(ctx context.Context, initRes acpsdk.InitializeResponse, spec SessionLaunchSpec) ([]acpsdk.McpServer, *acpsdk.SystemPrompt, error) {
	initCaps := initRes.AgentCapabilities
	mcpServers := []acpsdk.McpServer{}
	if s.hooks.buildMCPServers != nil {
		built, mcpErr := s.hooks.buildMCPServers(ctx, spec)
		if mcpErr != nil {
			return nil, nil, fmt.Errorf("%s: build mcp servers: %w", s.inst.backend, mcpErr)
		}
		if built != nil {
			mcpServers = built
		}
	} else if s.hooks.resolveMCPGateway != nil {
		cfg, enabled, mcpErr := s.hooks.resolveMCPGateway(ctx)
		if mcpErr != nil {
			return nil, nil, fmt.Errorf("%s: resolve mcp gateway: %w", s.inst.backend, mcpErr)
		}
		if enabled {
			mcpServers = BuildAdaptiveMCPServers(initCaps.McpCapabilities, cfg, s.hooks.selfExecutable)
		}
	}

	var sysPrompt *acpsdk.SystemPrompt
	if s.hooks.buildSystemPrompt != nil && s.canSendSystemPrompt(initRes) {
		builtPrompt, spErr := s.hooks.buildSystemPrompt(ctx, spec)
		if spErr != nil {
			return nil, nil, fmt.Errorf("%s: build system prompt: %w", s.inst.backend, spErr)
		}
		if builtPrompt != nil {
			sysPrompt = builtPrompt.toSDK()
		}
	}
	return mcpServers, sysPrompt, nil
}

func (s *acpSession) reloadHistory(ctx context.Context) ([]agents.NormalizedEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.host == nil || s.host.isClosed() {
		return nil, ErrSessionClosed
	}
	if s.turnRunning {
		return nil, ErrTurnInProgress
	}
	conn := s.host.connection()
	if conn == nil {
		return nil, ErrSessionClosed
	}
	initRes := s.host.initResponse()
	if !initRes.AgentCapabilities.LoadSession {
		return nil, fmt.Errorf("%s: acp agent does not support session/load", s.inst.backend)
	}

	s.host.beginOp()
	defer s.host.endOp()

	spec := SessionLaunchSpec{
		Directory:         s.inst.directory,
		Model:             s.model,
		PermissionMode:    s.permissionMode,
		NativeSessionID:   s.sessionID,
		IsResume:          true,
		AgentCapabilities: &initRes.AgentCapabilities,
	}
	mcpServers, sysPrompt, err := s.prepareOpenInputs(ctx, initRes, spec)
	if err != nil {
		return nil, err
	}

	collector := NewReplayCollector(s.inst.backend, s.inst.id, s.sessionID, s.now)
	s.setReplayCollector(collector)
	s.suppressUpdates.Store(true)
	loadRes, err := acpsdk.SendRequest[acpsdk.LoadSessionResponse](conn, ctx, acpsdk.AgentMethodSessionLoad, acpsdk.LoadSessionRequest{
		SessionId:    acpsdk.SessionId(s.sessionID),
		Cwd:          s.inst.directory,
		McpServers:   mcpServers,
		SystemPrompt: sysPrompt,
	})
	s.suppressUpdates.Store(false)
	s.setReplayCollector(nil)
	if err != nil {
		return nil, fmt.Errorf("%s: reload acp session: %w", s.inst.backend, err)
	}

	s.lastConfigOptions = loadRes.ConfigOptions
	s.modelConfigID = findModelConfigID(loadRes.ConfigOptions)
	s.thoughtLevelConfigID = findThoughtLevelConfigID(loadRes.ConfigOptions)
	return collector.Finish(), nil
}

func (s *acpSession) sendCloseBestEffort(sessionID string) {
	if s.host == nil || sessionID == "" || s.host.isClosed() {
		return
	}
	if s.host.initCaps().SessionCapabilities.Close == nil {
		return
	}
	conn := s.host.connection()
	if conn == nil {
		return
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = acpsdk.SendRequest[acpsdk.CloseSessionResponse](conn, closeCtx, acpsdk.AgentMethodSessionClose, acpsdk.CloseSessionRequest{
		SessionId: acpsdk.SessionId(sessionID),
	})
}

func (s *acpSession) canSendSystemPrompt(initRes acpsdk.InitializeResponse) bool {
	if s.hooks.supportsSystemPrompt != nil {
		return s.hooks.supportsSystemPrompt(initRes)
	}
	return initRes.AgentCapabilities.SessionCapabilities.SystemPrompt != nil
}

func (s *acpSession) mappedACPModeID(permMode string) string {
	if s.hooks.resolveACPModeID != nil {
		return s.hooks.resolveACPModeID(permMode)
	}
	if permMode == PermissionModeAuto {
		return "auto"
	}
	return ""
}

func (s *acpSession) applyModelLocked(ctx context.Context, rawModel string) error {
	conn := s.host.connection()
	if conn == nil {
		return ErrSessionClosed
	}
	if s.hooks.setModelHook != nil {
		return s.hooks.setModelHook(ctx, conn, s.sessionID, rawModel)
	}

	modelID, variant := splitModelVariant(rawModel)
	var err error
	if s.modelConfigID != "" {
		_, err = acpsdk.SendRequest[acpsdk.SetSessionConfigOptionResponse](conn, ctx, acpsdk.AgentMethodSessionSetConfigOption, acpsdk.SetSessionConfigOptionRequest{
			ValueId: &acpsdk.SetSessionConfigOptionValueId{
				SessionId: acpsdk.SessionId(s.sessionID),
				ConfigId:  s.modelConfigID,
				Value:     acpsdk.SessionConfigValueId(modelID),
			},
		})
	} else {
		// Try standard session/set_config_option first; fall back to legacy session/set_model
		// on -32601 Method not found for ACP agents built on earlier schema drafts.
		_, err = acpsdk.SendRequest[acpsdk.SetSessionConfigOptionResponse](conn, ctx, acpsdk.AgentMethodSessionSetConfigOption, acpsdk.SetSessionConfigOptionRequest{
			ValueId: &acpsdk.SetSessionConfigOptionValueId{
				SessionId: acpsdk.SessionId(s.sessionID),
				ConfigId:  "model",
				Value:     acpsdk.SessionConfigValueId(modelID),
			},
		})
		if err != nil {
			var reqErr *acpsdk.RequestError
			if errors.As(err, &reqErr) && reqErr.Code == -32601 {
				_, err = acpsdk.SendRequest[json.RawMessage](conn, ctx, "session/set_model", struct {
					SessionID string `json:"sessionId"`
					ModelID   string `json:"modelId"`
				}{
					SessionID: s.sessionID,
					ModelID:   modelID,
				})
			}
		}
	}
	if err != nil {
		return err
	}

	if variant != "" {
		tlConfigID := s.thoughtLevelConfigID
		if tlConfigID == "" {
			tlConfigID = "thought_level"
		}
		_, _ = acpsdk.SendRequest[acpsdk.SetSessionConfigOptionResponse](conn, ctx, acpsdk.AgentMethodSessionSetConfigOption, acpsdk.SetSessionConfigOptionRequest{
			ValueId: &acpsdk.SetSessionConfigOptionValueId{
				SessionId: acpsdk.SessionId(s.sessionID),
				ConfigId:  tlConfigID,
				Value:     acpsdk.SessionConfigValueId(variant),
			},
		})
	}
	return nil
}

func (s *acpSession) isClosed() bool {
	s.mu.Lock()
	closed := s.closed
	host := s.host
	s.mu.Unlock()
	if closed {
		return true
	}
	return host == nil || host.isClosed()
}

func (s *acpSession) onHostExited() {
	s.mu.Lock()
	wasRunning := s.turnRunning
	turnID := s.normalizer.CurrentTurnID()
	s.closed = true
	s.turnRunning = false
	if s.turnCancel != nil {
		s.turnCancel()
		s.turnCancel = nil
	}
	s.doneOnce.Do(func() { close(s.done) })
	sessionID := s.sessionID
	s.mu.Unlock()

	if sessionID != "" {
		s.inst.removeSession(sessionID)
	}
	s.cancelAllPendingPermissions()

	if wasRunning {
		if turnID == "" {
			turnID = "turn-abrupt"
		}
		s.inst.broadcast(agents.NormalizedEvent{
			InstanceID: s.inst.id,
			SessionID:  sessionID,
			Backend:    s.inst.backend,
			Timestamp:  s.now(),
			Type:       agents.EventTurn,
			Turn: &agents.TurnPayload{
				ID:      turnID,
				Phase:   agents.TurnEnded,
				Outcome: agents.TurnFailed,
			},
		})
		s.inst.broadcast(agents.NormalizedEvent{
			InstanceID: s.inst.id,
			SessionID:  sessionID,
			Backend:    s.inst.backend,
			Timestamp:  s.now(),
			Type:       agents.EventError,
			Error: &agents.ErrorPayload{
				Code:    "process_exited",
				Message: fmt.Sprintf("%s acp child exited unexpectedly", s.inst.backend),
			},
		})
	}
}

func (s *acpSession) currentPermissionMode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.permissionMode
}

func (s *acpSession) handlePermissionRequest(ctx context.Context, req acpsdk.RequestPermissionRequest) (acpsdk.RequestPermissionResponse, error) {
	if s.currentPermissionMode() == PermissionModeAuto {
		return selectPermissionResponse(req.Options, true), nil
	}

	reqID := fmt.Sprintf("perm-%d", s.permSeq.Add(1))
	title := ""
	if req.ToolCall.Title.Ptr() != nil {
		title = *req.ToolCall.Title.Ptr()
	}
	if title == "" && req.ToolCall.Name.Ptr() != nil {
		title = *req.ToolCall.Name.Ptr()
	}
	if title == "" {
		title = "Tool approval"
	}

	var resources []string
	if locs, ok := req.ToolCall.Locations.Value(); ok {
		for _, loc := range locs {
			if loc.Path != "" {
				resources = append(resources, loc.Path)
			}
		}
	}

	replyCh := make(chan string, 1)
	perm := agents.PermissionRequest{
		ID:        reqID,
		SessionID: s.sessionID,
		Action:    title,
		Resources: resources,
		Message:   title,
	}

	s.permMu.Lock()
	s.pendingPerms[reqID] = &pendingPermission{
		id:          reqID,
		permRequest: perm,
		replyCh:     replyCh,
	}
	s.permMu.Unlock()

	s.inst.broadcast(agents.NormalizedEvent{
		InstanceID: s.inst.id,
		SessionID:  s.sessionID,
		Backend:    s.inst.backend,
		Timestamp:  s.now(),
		Type:       agents.EventInteraction,
		Interaction: &agents.InteractionPayload{
			ID:         reqID,
			Kind:       agents.InteractionPermission,
			Phase:      agents.InteractionRequested,
			Permission: &perm,
		},
	})

	select {
	case decision := <-replyCh:
		if decision == "reject" {
			return selectPermissionResponse(req.Options, false), nil
		}
		return selectPermissionResponse(req.Options, true), nil
	case <-ctx.Done():
		s.removeAndResolvePermission(reqID)
		return acpsdk.RequestPermissionResponse{
			Outcome: acpsdk.NewRequestPermissionOutcomeCancelled(),
		}, nil
	case <-s.done:
		s.removeAndResolvePermission(reqID)
		return acpsdk.RequestPermissionResponse{
			Outcome: acpsdk.NewRequestPermissionOutcomeCancelled(),
		}, nil
	}
}

func selectPermissionResponse(options []acpsdk.PermissionOption, allow bool) acpsdk.RequestPermissionResponse {
	if allow {
		for _, opt := range options {
			if opt.Kind == acpsdk.PermissionOptionKindAllowOnce || opt.Kind == acpsdk.PermissionOptionKindAllowAlways {
				return acpsdk.RequestPermissionResponse{
					Outcome: acpsdk.NewRequestPermissionOutcomeSelected(opt.OptionId),
				}
			}
		}
		if len(options) > 0 {
			return acpsdk.RequestPermissionResponse{
				Outcome: acpsdk.NewRequestPermissionOutcomeSelected(options[0].OptionId),
			}
		}
		return acpsdk.RequestPermissionResponse{
			Outcome: acpsdk.NewRequestPermissionOutcomeCancelled(),
		}
	}

	for _, opt := range options {
		if opt.Kind == acpsdk.PermissionOptionKindRejectOnce || opt.Kind == acpsdk.PermissionOptionKindRejectAlways {
			return acpsdk.RequestPermissionResponse{
				Outcome: acpsdk.NewRequestPermissionOutcomeSelected(opt.OptionId),
			}
		}
	}
	return acpsdk.RequestPermissionResponse{
		Outcome: acpsdk.NewRequestPermissionOutcomeCancelled(),
	}
}

func (s *acpSession) removeAndResolvePermission(requestID string) {
	s.permMu.Lock()
	_, ok := s.pendingPerms[requestID]
	if ok {
		delete(s.pendingPerms, requestID)
	}
	s.permMu.Unlock()
	if ok {
		s.inst.broadcast(agents.NormalizedEvent{
			InstanceID: s.inst.id,
			SessionID:  s.sessionID,
			Backend:    s.inst.backend,
			Timestamp:  s.now(),
			Type:       agents.EventInteraction,
			Interaction: &agents.InteractionPayload{
				ID:    requestID,
				Kind:  agents.InteractionPermission,
				Phase: agents.InteractionResolved,
			},
		})
	}
}

func (s *acpSession) cancelAllPendingPermissions() {
	s.permMu.Lock()
	ids := make([]string, 0, len(s.pendingPerms))
	for id := range s.pendingPerms {
		ids = append(ids, id)
	}
	s.pendingPerms = make(map[string]*pendingPermission)
	s.permMu.Unlock()

	for _, id := range ids {
		s.inst.broadcast(agents.NormalizedEvent{
			InstanceID: s.inst.id,
			SessionID:  s.sessionID,
			Backend:    s.inst.backend,
			Timestamp:  s.now(),
			Type:       agents.EventInteraction,
			Interaction: &agents.InteractionPayload{
				ID:    id,
				Kind:  agents.InteractionPermission,
				Phase: agents.InteractionResolved,
			},
		})
	}
}

func (s *acpSession) replyPermission(requestID, decision string) error {
	s.permMu.Lock()
	pending, ok := s.pendingPerms[requestID]
	if ok {
		delete(s.pendingPerms, requestID)
	}
	s.permMu.Unlock()

	if !ok {
		return fmt.Errorf("%w: permission %q not pending", agents.ErrReplyExpired, requestID)
	}

	pending.replyCh <- decision

	s.inst.broadcast(agents.NormalizedEvent{
		InstanceID: s.inst.id,
		SessionID:  s.sessionID,
		Backend:    s.inst.backend,
		Timestamp:  s.now(),
		Type:       agents.EventInteraction,
		Interaction: &agents.InteractionPayload{
			ID:    requestID,
			Kind:  agents.InteractionPermission,
			Phase: agents.InteractionResolved,
		},
	})
	return nil
}

func (s *acpSession) listPermissions() []agents.PermissionRequest {
	s.permMu.Lock()
	defer s.permMu.Unlock()

	res := make([]agents.PermissionRequest, 0, len(s.pendingPerms))
	for _, p := range s.pendingPerms {
		res = append(res, p.permRequest)
	}
	return res
}

func (s *acpSession) handleElicitationCreate(ctx context.Context, req *acpsdk.CreateElicitationForm) (acpsdk.CreateElicitationResponse, error) {
	s.mu.Lock()
	closed := s.closed
	host := s.host
	s.mu.Unlock()

	if closed || host == nil || !host.hooks.enableElicitation {
		return acpsdk.CreateElicitationResponse{
			Cancel: &acpsdk.CreateElicitationCancel{Action: agents.FormActionCancel},
		}, nil
	}

	formID := fmt.Sprintf("frm-%d", s.formSeq.Add(1))
	formInfo, err := convertElicitationSchemaToForm(formID, s.sessionID, req)
	if err != nil {
		return acpsdk.CreateElicitationResponse{}, acpsdk.NewInvalidParams(map[string]any{"error": err.Error()})
	}

	replyCh := make(chan formReply, 1)
	s.formMu.Lock()
	s.pendingForms[formID] = &pendingForm{
		id:      formID,
		info:    formInfo,
		schema:  req.RequestedSchema,
		replyCh: replyCh,
	}
	s.formMu.Unlock()

	s.inst.broadcast(agents.NormalizedEvent{
		InstanceID: s.inst.id,
		SessionID:  s.sessionID,
		Backend:    s.inst.backend,
		Timestamp:  s.now(),
		Type:       agents.EventInteraction,
		Interaction: &agents.InteractionPayload{
			ID:    formID,
			Kind:  agents.InteractionForm,
			Phase: agents.InteractionRequested,
			Form:  &formInfo,
		},
	})

	select {
	case reply := <-replyCh:
		switch reply.action {
		case agents.FormActionDecline:
			return acpsdk.CreateElicitationResponse{
				Decline: &acpsdk.CreateElicitationDecline{Action: agents.FormActionDecline},
			}, nil
		case agents.FormActionCancel:
			return acpsdk.CreateElicitationResponse{
				Cancel: &acpsdk.CreateElicitationCancel{Action: agents.FormActionCancel},
			}, nil
		default:
			return acpsdk.CreateElicitationResponse{
				Accept: &acpsdk.CreateElicitationAccept{
					Action:  agents.FormActionAccept,
					Content: reply.content,
				},
			}, nil
		}
	case <-ctx.Done():
		s.removeAndResolveForm(formID)
		return acpsdk.CreateElicitationResponse{
			Cancel: &acpsdk.CreateElicitationCancel{Action: agents.FormActionCancel},
		}, nil
	case <-s.done:
		s.removeAndResolveForm(formID)
		return acpsdk.CreateElicitationResponse{
			Cancel: &acpsdk.CreateElicitationCancel{Action: agents.FormActionCancel},
		}, nil
	}
}

func (s *acpSession) removeAndResolveForm(formID string) {
	s.formMu.Lock()
	_, ok := s.pendingForms[formID]
	if ok {
		delete(s.pendingForms, formID)
	}
	s.formMu.Unlock()
	if ok {
		s.inst.broadcast(agents.NormalizedEvent{
			InstanceID: s.inst.id,
			SessionID:  s.sessionID,
			Backend:    s.inst.backend,
			Timestamp:  s.now(),
			Type:       agents.EventInteraction,
			Interaction: &agents.InteractionPayload{
				ID:    formID,
				Kind:  agents.InteractionForm,
				Phase: agents.InteractionResolved,
			},
		})
	}
}

func (s *acpSession) cancelAllPendingForms() {
	s.formMu.Lock()
	pendingList := make([]*pendingForm, 0, len(s.pendingForms))
	for _, p := range s.pendingForms {
		pendingList = append(pendingList, p)
	}
	s.pendingForms = make(map[string]*pendingForm)
	s.formMu.Unlock()

	for _, p := range pendingList {
		select {
		case p.replyCh <- formReply{action: agents.FormActionCancel}:
		default:
		}
		s.inst.broadcast(agents.NormalizedEvent{
			InstanceID: s.inst.id,
			SessionID:  s.sessionID,
			Backend:    s.inst.backend,
			Timestamp:  s.now(),
			Type:       agents.EventInteraction,
			Interaction: &agents.InteractionPayload{
				ID:    p.id,
				Kind:  agents.InteractionForm,
				Phase: agents.InteractionResolved,
			},
		})
	}
}

func (s *acpSession) replyForm(formID string, answer map[string]any, action string) error {
	normalizedAction := strings.ToLower(strings.TrimSpace(action))
	if normalizedAction == "" {
		normalizedAction = agents.FormActionAccept
	}
	switch normalizedAction {
	case agents.FormActionAccept, agents.FormActionDecline, agents.FormActionCancel:
	default:
		return fmt.Errorf("acp: invalid form action %q", action)
	}

	s.formMu.Lock()
	pending, ok := s.pendingForms[formID]
	if !ok {
		s.formMu.Unlock()
		return fmt.Errorf("%w: form %q not pending", agents.ErrReplyExpired, formID)
	}
	var content map[string]acpsdk.ElicitationContentValue
	if normalizedAction == agents.FormActionAccept {
		var err error
		content, err = convertFormAnswerToElicitationContent(pending.schema, answer)
		if err != nil {
			s.formMu.Unlock()
			return fmt.Errorf("acp: invalid form answer: %w", err)
		}
	}
	delete(s.pendingForms, formID)
	s.formMu.Unlock()

	pending.replyCh <- formReply{
		action:  normalizedAction,
		content: content,
	}

	s.inst.broadcast(agents.NormalizedEvent{
		InstanceID: s.inst.id,
		SessionID:  s.sessionID,
		Backend:    s.inst.backend,
		Timestamp:  s.now(),
		Type:       agents.EventInteraction,
		Interaction: &agents.InteractionPayload{
			ID:    formID,
			Kind:  agents.InteractionForm,
			Phase: agents.InteractionResolved,
		},
	})
	return nil
}

func (s *acpSession) listForms() []agents.FormInfo {
	s.formMu.Lock()
	defer s.formMu.Unlock()

	res := make([]agents.FormInfo, 0, len(s.pendingForms))
	for _, p := range s.pendingForms {
		res = append(res, p.info)
	}
	return res
}

func (s *acpSession) isTurnRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && s.turnRunning
}

func (s *acpSession) sendTurn(text, model, permissionMode string, images []agents.ImageAttachment) error {
	s.mu.Lock()
	if s.closed || s.host == nil || s.host.isClosed() {
		s.mu.Unlock()
		return ErrSessionClosed
	}
	if s.turnRunning {
		s.mu.Unlock()
		return ErrTurnInProgress
	}
	conn := s.host.connection()
	if conn == nil {
		s.mu.Unlock()
		return ErrSessionClosed
	}

	s.turnRunning = true
	s.promptDispatched = false
	s.host.beginOp()

	permChanged := permissionMode != "" && permissionMode != s.permissionMode
	if permissionMode != "" {
		s.permissionMode = permissionMode
	}

	turnCtx, turnCancel := context.WithCancel(s.inst.ctx)
	s.turnCancel = turnCancel
	host := s.host
	s.mu.Unlock()

	turnID := fmt.Sprintf("turn-%d", s.now().UnixNano())
	s.normalizer.StartTurn(turnID)

	s.inst.broadcast(agents.NormalizedEvent{
		InstanceID: s.inst.id,
		SessionID:  s.sessionID,
		Backend:    s.inst.backend,
		Timestamp:  s.now(),
		Type:       agents.EventTurn,
		Turn: &agents.TurnPayload{
			ID:    turnID,
			Phase: agents.TurnStarted,
		},
	})

	go func() {
		defer func() {
			s.mu.Lock()
			if s.turnCancel != nil {
				s.turnCancel()
				s.turnCancel = nil
			}
			s.turnRunning = false
			s.mu.Unlock()
			host.endOp()
		}()

		if permChanged {
			if modeID := s.mappedACPModeID(permissionMode); modeID != "" && modeID != s.activeACPModeID {
				s.activeACPModeID = modeID
				_, _ = acpsdk.SendRequest[acpsdk.SetSessionModeResponse](conn, turnCtx, acpsdk.AgentMethodSessionSetMode, acpsdk.SetSessionModeRequest{
					SessionId: acpsdk.SessionId(s.sessionID),
					ModeId:    acpsdk.SessionModeId(modeID),
				})
			}
		}

		if model != "" && model != s.model {
			s.model = model
			s.normalizer.SetModel(model)
			_ = s.applyModelLocked(turnCtx, model)
		}

		blocks := make([]acpsdk.ContentBlock, 0, 1+len(images))
		if text != "" || len(images) == 0 {
			blocks = append(blocks, acpsdk.TextBlock(text))
		}
		for _, img := range images {
			block := acpsdk.ImageBlock(img.Data, img.MediaType)
			if img.URL != "" {
				block.Image.Uri = acpsdk.Ptr(img.URL)
			}
			blocks = append(blocks, block)
		}

		s.mu.Lock()
		if s.closed || turnCtx.Err() != nil {
			s.mu.Unlock()
			endEvents := s.normalizer.EndTurn(agents.TurnCancelled, nil)
			for _, ev := range endEvents {
				s.inst.broadcast(ev)
			}
			return
		}
		s.promptDispatched = true
		s.mu.Unlock()

		res, err := acpsdk.SendRequest[acpsdk.PromptResponse](conn, turnCtx, acpsdk.AgentMethodSessionPrompt, acpsdk.PromptRequest{
			SessionId: acpsdk.SessionId(s.sessionID),
			Prompt:    blocks,
		})

		s.mu.Lock()
		stillOpen := !s.closed
		s.mu.Unlock()
		if !stillOpen {
			// monitorConn already handled abrupt process exit for the running turn.
			return
		}

		outcome := agents.TurnCompleted
		var errDetail string
		if err != nil {
			if errors.Is(err, context.Canceled) || turnCtx.Err() != nil {
				outcome = agents.TurnCancelled
			} else {
				outcome = agents.TurnFailed
				errDetail = err.Error()
			}
		} else if res.StopReason == acpsdk.StopReasonCancelled {
			outcome = agents.TurnCancelled
		}

		endEvents := s.normalizer.EndTurn(outcome, res.Usage)
		for _, ev := range endEvents {
			s.inst.broadcast(ev)
		}
		if outcome == agents.TurnFailed && errDetail != "" {
			s.inst.broadcast(agents.NormalizedEvent{
				InstanceID: s.inst.id,
				SessionID:  s.sessionID,
				Backend:    s.inst.backend,
				Timestamp:  s.now(),
				Type:       agents.EventError,
				Error: &agents.ErrorPayload{
					Code:    "prompt_failed",
					Message: errDetail,
				},
			})
		}
	}()

	return nil
}

func (s *acpSession) interrupt(ctx context.Context) error {
	s.mu.Lock()
	if s.closed || !s.turnRunning || s.host == nil || s.host.isClosed() {
		s.mu.Unlock()
		return nil
	}
	sessionID := s.sessionID
	promptDispatched := s.promptDispatched
	turnCancel := s.turnCancel
	conn := s.host.connection()
	s.mu.Unlock()

	s.cancelAllPendingForms()

	if !promptDispatched || conn == nil {
		if turnCancel != nil {
			turnCancel()
		}
		return nil
	}

	cancelCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// ACP session/cancel is a notification (no response expected).
	err := conn.SendNotification(cancelCtx, acpsdk.AgentMethodSessionCancel, acpsdk.CancelNotification{
		SessionId: acpsdk.SessionId(sessionID),
	})
	if err != nil && turnCancel != nil {
		turnCancel()
	}
	return err
}

func (s *acpSession) closeLocalLocked() {
	if s.closed {
		return
	}
	s.closed = true
	if s.turnCancel != nil {
		s.turnCancel()
		s.turnCancel = nil
	}
	s.doneOnce.Do(func() { close(s.done) })
}

func (s *acpSession) closeLocalOnly() {
	s.mu.Lock()
	s.closeLocalLocked()
	s.mu.Unlock()
	s.cancelAllPendingPermissions()
	s.cancelAllPendingForms()
}

func (s *acpSession) close() error {
	s.mu.Lock()
	sessionID := s.sessionID
	host := s.host
	s.closeLocalLocked()
	s.mu.Unlock()

	if host != nil && sessionID != "" {
		host.unregisterSession(sessionID, s)
		s.sendCloseBestEffort(sessionID)
	}
	s.cancelAllPendingPermissions()
	s.cancelAllPendingForms()
	return nil
}

func normalizePermissionMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case PermissionModeAuto:
		return PermissionModeAuto
	case PermissionModeConfirm:
		return PermissionModeConfirm
	default:
		return ""
	}
}
