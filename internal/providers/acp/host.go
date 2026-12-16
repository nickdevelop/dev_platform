package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"

	"devplatform/internal/core/agents"
	"devplatform/internal/core/platform"
)

type hostHooks struct {
	backend            agents.BackendID
	clientName         string
	clientVersion      string
	enableElicitation  bool
	buildArgs          func(SessionLaunchSpec) []string
	resolveIdleTimeout func() time.Duration
	now                func() time.Time
}

// sharedHost manages a single long-lived ACP stdio child process per Adapter,
// multiplexing multiple sessions across workspaces over one SDK connection.
type sharedHost struct {
	hooks hostHooks

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	mu            sync.Mutex
	cmd           *exec.Cmd
	stdin         io.WriteCloser
	conn          *acpsdk.Connection
	initRes       acpsdk.InitializeResponse
	closed        bool
	waitOnce      sync.Once
	idleTimer     *time.Timer
	activeOps     int
	sessions      map[string]*acpSession
	earlyCommands map[string][]agents.PlatformCommand
}

func newSharedHost(hooks hostHooks) *sharedHost {
	if hooks.now == nil {
		hooks.now = func() time.Time { return time.Now().UTC() }
	}
	if hooks.clientName == "" {
		hooks.clientName = "dev_platform"
	}
	if hooks.clientVersion == "" {
		hooks.clientVersion = "1.0.0"
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &sharedHost{
		hooks:         hooks,
		ctx:           ctx,
		cancel:        cancel,
		done:          make(chan struct{}),
		sessions:      make(map[string]*acpSession),
		earlyCommands: make(map[string][]agents.PlatformCommand),
	}
}

func (h *sharedHost) start(ctx context.Context, executable, workDir string, env []string) error {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return ErrSessionClosed
	}

	var args []string
	if h.hooks.buildArgs != nil {
		args = h.hooks.buildArgs(SessionLaunchSpec{Directory: workDir})
	}

	cmd := exec.CommandContext(h.ctx, executable, args...)
	if workDir != "" {
		cmd.Dir = workDir
	}
	if len(env) > 0 {
		cmd.Env = env
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		h.mu.Unlock()
		return fmt.Errorf("%s: stdin pipe: %w", h.hooks.backend, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		h.mu.Unlock()
		return fmt.Errorf("%s: stdout pipe: %w", h.hooks.backend, err)
	}

	if err := platform.New().Process().ConfigureDetached(cmd); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		h.mu.Unlock()
		return fmt.Errorf("%s: configure child process: %w", h.hooks.backend, err)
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
		h.mu.Unlock()
		return fmt.Errorf("%s: start process: %w", h.hooks.backend, err)
	}
	if err := platform.New().Process().Attach(cmd.Process); err != nil {
		_ = platform.New().Process().Terminate(cmd.Process.Pid)
		_ = cmd.Wait()
		h.mu.Unlock()
		return fmt.Errorf("%s: supervise child process: %w", h.hooks.backend, err)
	}

	h.cmd = cmd
	h.stdin = stdin
	h.conn = acpsdk.NewConnection(h.handleInbound, stdin, stdout)
	conn := h.conn
	h.mu.Unlock()

	go h.monitorConn(stdout)

	clientCaps := acpsdk.ClientCapabilities{}
	if h.hooks.enableElicitation {
		clientCaps.Elicitation = &acpsdk.ElicitationCapabilities{
			Form: &acpsdk.ElicitationFormCapabilities{},
		}
	}

	initRes, err := acpsdk.SendRequest[acpsdk.InitializeResponse](conn, ctx, acpsdk.AgentMethodInitialize, acpsdk.InitializeRequest{
		ProtocolVersion: acpsdk.ProtocolVersionNumber,
		ClientInfo: &acpsdk.Implementation{
			Name:    h.hooks.clientName,
			Version: h.hooks.clientVersion,
		},
		ClientCapabilities: clientCaps,
	})
	if err != nil {
		h.closeAndWait()
		return fmt.Errorf("%s: initialize acp: %w", h.hooks.backend, err)
	}

	h.mu.Lock()
	h.initRes = initRes
	h.resetIdleTimerLocked()
	h.mu.Unlock()
	return nil
}

func (h *sharedHost) isClosed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.closed
}

func (h *sharedHost) initCaps() acpsdk.AgentCapabilities {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.initRes.AgentCapabilities
}

func (h *sharedHost) initResponse() acpsdk.InitializeResponse {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.initRes
}

func (h *sharedHost) connection() *acpsdk.Connection {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.conn
}

func (h *sharedHost) registerSession(sessionID string, s *acpSession) {
	if sessionID == "" || s == nil {
		return
	}
	h.mu.Lock()
	h.sessions[sessionID] = s
	early, hasEarly := h.earlyCommands[sessionID]
	if hasEarly {
		delete(h.earlyCommands, sessionID)
	}
	h.mu.Unlock()
	if hasEarly {
		s.setCommands(early)
	}
}

func (h *sharedHost) unregisterSession(sessionID string, s *acpSession) {
	if sessionID == "" {
		return
	}
	h.mu.Lock()
	if cur, ok := h.sessions[sessionID]; ok && (s == nil || cur == s) {
		delete(h.sessions, sessionID)
	}
	h.mu.Unlock()
}

func (h *sharedHost) getSession(sessionID string) *acpSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sessions[sessionID]
}

func (h *sharedHost) beginOp() {
	h.mu.Lock()
	h.activeOps++
	if h.idleTimer != nil {
		h.idleTimer.Stop()
	}
	h.mu.Unlock()
}

func (h *sharedHost) endOp() {
	h.mu.Lock()
	if h.activeOps > 0 {
		h.activeOps--
	}
	h.resetIdleTimerLocked()
	h.mu.Unlock()
}

func (h *sharedHost) resetIdleTimerLocked() {
	if h.idleTimer != nil {
		h.idleTimer.Stop()
		h.idleTimer = nil
	}
	if h.closed || h.activeOps > 0 {
		return
	}
	timeout := defaultIdleTimeout
	if h.hooks.resolveIdleTimeout != nil {
		if d := h.hooks.resolveIdleTimeout(); d > 0 {
			timeout = d
		}
	}
	h.idleTimer = time.AfterFunc(timeout, func() {
		h.mu.Lock()
		if h.closed || h.activeOps > 0 {
			h.mu.Unlock()
			return
		}
		_ = h.closeLocked()
		h.mu.Unlock()
		h.waitCmd()
	})
}

func (h *sharedHost) waitCmd() {
	h.waitOnce.Do(func() {
		if h.cmd != nil {
			_ = h.cmd.Wait()
		}
	})
}

func (h *sharedHost) monitorConn(stdout io.ReadCloser) {
	defer stdout.Close()
	defer close(h.done)
	defer h.waitCmd()

	<-h.conn.Done()

	h.mu.Lock()
	h.closed = true
	if h.idleTimer != nil {
		h.idleTimer.Stop()
		h.idleTimer = nil
	}
	sessions := make([]*acpSession, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.sessions = make(map[string]*acpSession)
	h.mu.Unlock()

	for _, s := range sessions {
		s.onHostExited()
	}
}

func (h *sharedHost) closeLocked() error {
	if h.closed {
		return nil
	}
	h.closed = true
	h.cancel()
	if h.idleTimer != nil {
		h.idleTimer.Stop()
		h.idleTimer = nil
	}
	if h.stdin != nil {
		_ = h.stdin.Close()
	}
	if h.cmd != nil && h.cmd.Process != nil {
		_ = platform.New().Process().Terminate(h.cmd.Process.Pid)
	}
	return nil
}

func (h *sharedHost) closeAndWait() {
	h.mu.Lock()
	_ = h.closeLocked()
	sessions := make([]*acpSession, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.sessions = make(map[string]*acpSession)
	h.mu.Unlock()

	for _, s := range sessions {
		s.closeLocalOnly()
	}
	h.waitCmd()
}

func (h *sharedHost) handleInbound(ctx context.Context, method string, params json.RawMessage) (any, *acpsdk.RequestError) {
	switch method {
	case acpsdk.ClientMethodSessionRequestPermission:
		var req acpsdk.RequestPermissionRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, acpsdk.NewInvalidParams(map[string]any{"error": err.Error()})
		}
		if err := req.Validate(); err != nil {
			return nil, acpsdk.NewInvalidParams(map[string]any{"error": err.Error()})
		}
		sess := h.getSession(string(req.SessionId))
		if sess == nil {
			return acpsdk.RequestPermissionResponse{
				Outcome: acpsdk.NewRequestPermissionOutcomeCancelled(),
			}, nil
		}
		resp, err := sess.handlePermissionRequest(ctx, req)
		if err != nil {
			if re, ok := err.(*acpsdk.RequestError); ok {
				return nil, re
			}
			return nil, acpsdk.NewInternalError(map[string]any{"error": err.Error()})
		}
		return resp, nil

	case acpsdk.ClientMethodSessionUpdate:
		var notif acpsdk.SessionNotification
		if err := json.Unmarshal(params, &notif); err != nil {
			return nil, acpsdk.NewInvalidParams(map[string]any{"error": err.Error()})
		}
		if err := notif.Validate(); err != nil {
			return nil, acpsdk.NewInvalidParams(map[string]any{"error": err.Error()})
		}
		sid := string(notif.SessionId)
		sess := h.getSession(sid)
		if notif.Update.AvailableCommandsUpdate != nil {
			cmds := ConvertAvailableCommands(notif.Update.AvailableCommandsUpdate.AvailableCommands)
			if sess != nil {
				sess.setCommands(cmds)
			} else if sid != "" {
				h.mu.Lock()
				if len(h.earlyCommands) < 64 {
					h.earlyCommands[sid] = cmds
				}
				h.mu.Unlock()
			}
		}
		if sess != nil {
			if collector := sess.activeReplayCollector(); collector != nil {
				collector.Collect(notif.Update)
			}
		}
		if sess == nil || sess.suppressUpdates.Load() {
			return nil, nil
		}
		events := sess.normalizer.NormalizeUpdate(notif.Update)
		for _, ev := range events {
			sess.inst.broadcast(ev)
		}
		return nil, nil

	case acpsdk.ClientMethodElicitationCreate:
		var req acpsdk.CreateElicitationRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, acpsdk.NewInvalidParams(map[string]any{"error": err.Error()})
		}
		if err := req.Validate(); err != nil {
			return nil, acpsdk.NewInvalidParams(map[string]any{"error": err.Error()})
		}
		if req.Form == nil || (req.Form.Mode != "" && req.Form.Mode != "form") {
			return nil, acpsdk.NewInvalidParams(map[string]any{"error": "only form elicitation mode is supported"})
		}
		if !h.hooks.enableElicitation || req.Form.Session == nil || req.Form.Session.SessionId == "" {
			return acpsdk.CreateElicitationResponse{
				Cancel: &acpsdk.CreateElicitationCancel{Action: agents.FormActionCancel},
			}, nil
		}
		sess := h.getSession(string(req.Form.Session.SessionId))
		if sess == nil {
			return acpsdk.CreateElicitationResponse{
				Cancel: &acpsdk.CreateElicitationCancel{Action: agents.FormActionCancel},
			}, nil
		}
		resp, err := sess.handleElicitationCreate(ctx, req.Form)
		if err != nil {
			if re, ok := err.(*acpsdk.RequestError); ok {
				return nil, re
			}
			return nil, acpsdk.NewInternalError(map[string]any{"error": err.Error()})
		}
		return resp, nil

	case acpsdk.ClientMethodElicitationComplete:
		return nil, nil

	default:
		// Client-side FS and terminal capabilities are explicitly disabled.
		return nil, acpsdk.NewMethodNotFound(method)
	}
}
