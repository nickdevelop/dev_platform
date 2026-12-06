package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"

	"devplatform/internal/core/agents"
	"devplatform/internal/core/platform"
)

var (
	// ErrSessionClosed indicates the underlying ACP stdio session process is closed.
	ErrSessionClosed = errors.New("acp: session process closed")
	// ErrTurnInProgress indicates a prompt turn is already running for this session.
	ErrTurnInProgress = errors.New("acp: turn already in progress")
)

type pendingPermission struct {
	id          string
	permRequest agents.PermissionRequest
	replyCh     chan string
}

type sessionHooks struct {
	clientName           string
	clientVersion        string
	buildArgs            func(SessionLaunchSpec) []string
	prepareWorkspace     func(context.Context, string) error
	buildMCPServers      func(context.Context, SessionLaunchSpec) ([]acpsdk.McpServer, error)
	buildSystemPrompt    func(context.Context, SessionLaunchSpec) (*SystemPromptSpec, error)
	supportsSystemPrompt func(acpsdk.InitializeResponse) bool
	resolveACPModeID     func(string) string
	setModelHook         func(context.Context, *acpsdk.Connection, string, string) error
	onSessionOpened      func(context.Context, SessionOpenInfo)
	normalizeHook        NormalizeUpdateHook
}

// acpSession manages one long-lived ACP stdio child process and its SDK connection.
type acpSession struct {
	inst           *instance
	sessionID      string
	model          string
	permissionMode string
	idleTimeout    time.Duration
	now            func() time.Time
	hooks          sessionHooks

	mu               sync.Mutex
	cmd              *exec.Cmd
	stdin            io.WriteCloser
	conn             *acpsdk.Connection
	normalizer       *EventNormalizer
	idleTimer        *time.Timer
	turnRunning      bool
	promptDispatched bool
	turnCancel       context.CancelFunc
	closed           bool
	done             chan struct{}
	waitOnce         sync.Once
	modelConfigID    acpsdk.SessionConfigId
	activeACPModeID  string
	suppressUpdates  atomic.Bool
	permSeq          atomic.Uint64
	permMu           sync.Mutex
	pendingPerms     map[string]*pendingPermission
}

func newACPSession(
	inst *instance,
	sessionID string,
	model string,
	permissionMode string,
	idleTimeout time.Duration,
	now func() time.Time,
	hooks sessionHooks,
) *acpSession {
	if idleTimeout <= 0 {
		idleTimeout = 10 * time.Minute
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	if hooks.clientName == "" {
		hooks.clientName = "dev_platform"
	}
	if hooks.clientVersion == "" {
		hooks.clientVersion = "1.0.0"
	}
	norm := NewEventNormalizer(inst.backend, inst.id, sessionID, now, hooks.normalizeHook)
	norm.SetModel(model)
	return &acpSession{
		inst:           inst,
		sessionID:      sessionID,
		model:          model,
		permissionMode: permissionMode,
		idleTimeout:    idleTimeout,
		now:            now,
		hooks:          hooks,
		normalizer:     norm,
		done:           make(chan struct{}),
		pendingPerms:   make(map[string]*pendingPermission),
	}
}

func (s *acpSession) start(ctx context.Context, executable string, env []string, onBound func(string) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrSessionClosed
	}

	if s.hooks.prepareWorkspace != nil {
		if err := s.hooks.prepareWorkspace(ctx, s.inst.directory); err != nil {
			return fmt.Errorf("%s: prepare workspace: %w", s.inst.backend, err)
		}
	}

	spec := SessionLaunchSpec{
		Directory:       s.inst.directory,
		Model:           s.model,
		PermissionMode:  s.permissionMode,
		NativeSessionID: s.sessionID,
		IsResume:        s.sessionID != "",
	}

	var args []string
	if s.hooks.buildArgs != nil {
		args = s.hooks.buildArgs(spec)
	}

	cmd := exec.CommandContext(s.inst.ctx, executable, args...)
	cmd.Dir = s.inst.directory
	if len(env) > 0 {
		cmd.Env = env
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("%s: stdin pipe: %w", s.inst.backend, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("%s: stdout pipe: %w", s.inst.backend, err)
	}

	if err := platform.New().Process().ConfigureDetached(cmd); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return fmt.Errorf("%s: configure child process: %w", s.inst.backend, err)
	}

	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return platform.New().Process().Terminate(cmd.Process.Pid)
	}
	cmd.WaitDelay = 2 * time.Second

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return fmt.Errorf("%s: start process: %w", s.inst.backend, err)
	}
	if err := platform.New().Process().Attach(cmd.Process); err != nil {
		_ = platform.New().Process().Terminate(cmd.Process.Pid)
		_ = cmd.Wait()
		return fmt.Errorf("%s: supervise child process: %w", s.inst.backend, err)
	}

	s.cmd = cmd
	s.stdin = stdin
	s.conn = acpsdk.NewConnection(s.handleInbound, stdin, stdout)

	go s.monitorConn(stdout)

	// Step 1: initialize (honestly advertise no client-side FS/Terminal capabilities).
	initRes, err := acpsdk.SendRequest[acpsdk.InitializeResponse](s.conn, ctx, acpsdk.AgentMethodInitialize, acpsdk.InitializeRequest{
		ProtocolVersion: acpsdk.ProtocolVersionNumber,
		ClientInfo: &acpsdk.Implementation{
			Name:    s.hooks.clientName,
			Version: s.hooks.clientVersion,
		},
		ClientCapabilities: acpsdk.ClientCapabilities{},
	})
	if err != nil {
		s.abortStartLocked()
		return fmt.Errorf("%s: initialize acp: %w", s.inst.backend, err)
	}
	spec.AgentCapabilities = &initRes.AgentCapabilities

	mcpServers := []acpsdk.McpServer{}
	if s.hooks.buildMCPServers != nil {
		built, mcpErr := s.hooks.buildMCPServers(ctx, spec)
		if mcpErr != nil {
			s.abortStartLocked()
			return fmt.Errorf("%s: build mcp servers: %w", s.inst.backend, mcpErr)
		}
		if built != nil {
			mcpServers = built
		}
	}

	var sysPrompt *acpsdk.SystemPrompt
	if s.hooks.buildSystemPrompt != nil && s.canSendSystemPrompt(initRes) {
		builtPrompt, spErr := s.hooks.buildSystemPrompt(ctx, spec)
		if spErr != nil {
			s.abortStartLocked()
			return fmt.Errorf("%s: build system prompt: %w", s.inst.backend, spErr)
		}
		if builtPrompt != nil {
			sysPrompt = builtPrompt.toSDK()
		}
	}

	// Step 2: session/new or session/load
	var configOptions []acpsdk.SessionConfigOption
	var modes *acpsdk.SessionModeState

	if s.sessionID == "" {
		newRes, err := acpsdk.SendRequest[acpsdk.NewSessionResponse](s.conn, ctx, acpsdk.AgentMethodSessionNew, acpsdk.NewSessionRequest{
			Cwd:          s.inst.directory,
			McpServers:   mcpServers,
			SystemPrompt: sysPrompt,
		})
		if err != nil {
			s.abortStartLocked()
			return fmt.Errorf("%s: new acp session: %w", s.inst.backend, err)
		}
		configOptions = newRes.ConfigOptions
		modes = newRes.Modes
		if newRes.SessionId != "" {
			s.sessionID = string(newRes.SessionId)
			s.normalizer.SetSessionID(s.sessionID)
			if onBound != nil {
				if err := onBound(s.sessionID); err != nil {
					s.abortStartLocked()
					return err
				}
			}
		}
	} else {
		// Suppress history replay notifications emitted during session/load so they
		// do not duplicate messages into the live subscriber stream.
		s.suppressUpdates.Store(true)
		loadRes, err := acpsdk.SendRequest[acpsdk.LoadSessionResponse](s.conn, ctx, acpsdk.AgentMethodSessionLoad, acpsdk.LoadSessionRequest{
			SessionId:    acpsdk.SessionId(s.sessionID),
			Cwd:          s.inst.directory,
			McpServers:   mcpServers,
			SystemPrompt: sysPrompt,
		})
		s.suppressUpdates.Store(false)
		if err != nil {
			s.abortStartLocked()
			return fmt.Errorf("%s: load acp session: %w", s.inst.backend, err)
		}
		configOptions = loadRes.ConfigOptions
		modes = loadRes.Modes
	}

	s.modelConfigID = findModelConfigID(configOptions)
	if s.hooks.onSessionOpened != nil {
		s.hooks.onSessionOpened(ctx, SessionOpenInfo{
			SessionID:     s.sessionID,
			ConfigOptions: configOptions,
			Modes:         modes,
			Capabilities:  initRes.AgentCapabilities,
		})
	}

	// Step 3: set model if configured.
	if s.model != "" {
		_ = s.applyModelLocked(ctx, s.model)
	}

	// Step 4: set mode if mapped from permission mode and not already active.
	if modeID := s.mappedACPModeID(s.permissionMode); modeID != "" {
		if modes != nil && modes.CurrentModeId == acpsdk.SessionModeId(modeID) {
			s.activeACPModeID = modeID
		} else {
			s.activeACPModeID = modeID
			_, _ = acpsdk.SendRequest[acpsdk.SetSessionModeResponse](s.conn, ctx, acpsdk.AgentMethodSessionSetMode, acpsdk.SetSessionModeRequest{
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

	s.resetIdleTimerLocked()
	return nil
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

func findModelConfigID(options []acpsdk.SessionConfigOption) acpsdk.SessionConfigId {
	for _, opt := range options {
		if opt.Select == nil {
			continue
		}
		if opt.Select.Category != nil && *opt.Select.Category == acpsdk.SessionConfigOptionCategoryModel {
			return opt.Select.Id
		}
		if opt.Select.Id == "model" {
			return opt.Select.Id
		}
	}
	return ""
}

func (s *acpSession) applyModelLocked(ctx context.Context, model string) error {
	if s.hooks.setModelHook != nil {
		return s.hooks.setModelHook(ctx, s.conn, s.sessionID, model)
	}
	if s.modelConfigID != "" {
		_, err := acpsdk.SendRequest[acpsdk.SetSessionConfigOptionResponse](s.conn, ctx, acpsdk.AgentMethodSessionSetConfigOption, acpsdk.SetSessionConfigOptionRequest{
			ValueId: &acpsdk.SetSessionConfigOptionValueId{
				SessionId: acpsdk.SessionId(s.sessionID),
				ConfigId:  s.modelConfigID,
				Value:     acpsdk.SessionConfigValueId(model),
			},
		})
		return err
	}
	// Try standard session/set_config_option first; fall back to legacy session/set_model
	// on -32601 Method not found for ACP agents built on earlier schema drafts.
	_, err := acpsdk.SendRequest[acpsdk.SetSessionConfigOptionResponse](s.conn, ctx, acpsdk.AgentMethodSessionSetConfigOption, acpsdk.SetSessionConfigOptionRequest{
		ValueId: &acpsdk.SetSessionConfigOptionValueId{
			SessionId: acpsdk.SessionId(s.sessionID),
			ConfigId:  "model",
			Value:     acpsdk.SessionConfigValueId(model),
		},
	})
	if err == nil {
		return nil
	}
	var reqErr *acpsdk.RequestError
	if errors.As(err, &reqErr) && reqErr.Code == -32601 {
		_, legacyErr := acpsdk.SendRequest[json.RawMessage](s.conn, ctx, "session/set_model", struct {
			SessionID string `json:"sessionId"`
			ModelID   string `json:"modelId"`
		}{
			SessionID: s.sessionID,
			ModelID:   model,
		})
		return legacyErr
	}
	return err
}

func (s *acpSession) waitCmd() {
	s.waitOnce.Do(func() {
		if s.cmd != nil {
			_ = s.cmd.Wait()
		}
	})
}

func (s *acpSession) monitorConn(stdout io.ReadCloser) {
	defer stdout.Close()
	defer close(s.done)
	defer func() {
		s.waitCmd()
		if s.sessionID != "" {
			s.inst.removeSession(s.sessionID)
		}
	}()

	<-s.conn.Done()

	s.mu.Lock()
	wasRunning := s.turnRunning
	turnID := s.normalizer.CurrentTurnID()
	s.closed = true
	s.turnRunning = false
	if s.idleTimer != nil {
		s.idleTimer.Stop()
	}
	s.mu.Unlock()

	s.cancelAllPendingPermissions()

	if wasRunning {
		if turnID == "" {
			turnID = "turn-abrupt"
		}
		s.inst.broadcast(agents.NormalizedEvent{
			InstanceID: s.inst.id,
			SessionID:  s.sessionID,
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
			SessionID:  s.sessionID,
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

func (s *acpSession) handleInbound(ctx context.Context, method string, params json.RawMessage) (any, *acpsdk.RequestError) {
	switch method {
	case acpsdk.ClientMethodSessionRequestPermission:
		var req acpsdk.RequestPermissionRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, acpsdk.NewInvalidParams(map[string]any{"error": err.Error()})
		}
		if err := req.Validate(); err != nil {
			return nil, acpsdk.NewInvalidParams(map[string]any{"error": err.Error()})
		}
		resp, err := s.handlePermissionRequest(ctx, req)
		if err != nil {
			if re, ok := err.(*acpsdk.RequestError); ok {
				return nil, re
			}
			return nil, acpsdk.NewInternalError(map[string]any{"error": err.Error()})
		}
		return resp, nil

	case acpsdk.ClientMethodSessionUpdate:
		if s.suppressUpdates.Load() {
			return nil, nil
		}
		var notif acpsdk.SessionNotification
		if err := json.Unmarshal(params, &notif); err != nil {
			return nil, acpsdk.NewInvalidParams(map[string]any{"error": err.Error()})
		}
		if err := notif.Validate(); err != nil {
			return nil, acpsdk.NewInvalidParams(map[string]any{"error": err.Error()})
		}
		events := s.normalizer.NormalizeUpdate(notif.Update)
		for _, ev := range events {
			s.inst.broadcast(ev)
		}
		return nil, nil

	default:
		// Client-side FS, terminal, and elicitation capabilities are explicitly disabled.
		return nil, acpsdk.NewMethodNotFound(method)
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

func (s *acpSession) resetIdleTimerLocked() {
	if s.idleTimer != nil {
		s.idleTimer.Stop()
	}
	s.idleTimer = time.AfterFunc(s.idleTimeout, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.closed && !s.turnRunning {
			_ = s.closeLocked()
		}
	})
}

func (s *acpSession) isTurnRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && s.turnRunning
}

func (s *acpSession) sendTurn(text, model, permissionMode string, images []agents.ImageAttachment) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrSessionClosed
	}
	if s.turnRunning {
		s.mu.Unlock()
		return ErrTurnInProgress
	}
	s.turnRunning = true
	s.promptDispatched = false
	if s.idleTimer != nil {
		s.idleTimer.Stop()
	}

	permChanged := permissionMode != "" && permissionMode != s.permissionMode
	if permissionMode != "" {
		s.permissionMode = permissionMode
	}

	turnCtx, turnCancel := context.WithCancel(s.inst.ctx)
	s.turnCancel = turnCancel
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
			s.resetIdleTimerLocked()
			s.mu.Unlock()
		}()

		if permChanged {
			if modeID := s.mappedACPModeID(permissionMode); modeID != "" && modeID != s.activeACPModeID {
				s.activeACPModeID = modeID
				_, _ = acpsdk.SendRequest[acpsdk.SetSessionModeResponse](s.conn, turnCtx, acpsdk.AgentMethodSessionSetMode, acpsdk.SetSessionModeRequest{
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

		res, err := acpsdk.SendRequest[acpsdk.PromptResponse](s.conn, turnCtx, acpsdk.AgentMethodSessionPrompt, acpsdk.PromptRequest{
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
	if s.closed || !s.turnRunning {
		s.mu.Unlock()
		return nil
	}
	sessionID := s.sessionID
	promptDispatched := s.promptDispatched
	turnCancel := s.turnCancel
	conn := s.conn
	s.mu.Unlock()

	if !promptDispatched {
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

func (s *acpSession) abortStartLocked() {
	_ = s.closeLocked()
	s.waitCmd()
}

func (s *acpSession) closeLocked() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.turnCancel != nil {
		s.turnCancel()
		s.turnCancel = nil
	}
	if s.idleTimer != nil {
		s.idleTimer.Stop()
	}
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	if s.cmd != nil && s.cmd.Process != nil {
		_ = platform.New().Process().Terminate(s.cmd.Process.Pid)
	}
	return nil
}

func (s *acpSession) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeLocked()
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
