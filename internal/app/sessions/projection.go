package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"devplatform/internal/app/database"
	"devplatform/internal/app/events"
	"devplatform/internal/core/agents"
)

const (
	maxRetainedTurnsPerSession = 5
	maxStepsPerTurn            = 120
	maxStepPreviewBytes        = 8 * 1024
	progressThrottleInterval   = 150 * time.Millisecond
	changesThrottleInterval    = 500 * time.Millisecond
	workspaceInspectTimeout    = 1500 * time.Millisecond
)

// WorkspaceFileChange mirrors a single workspace file change reported by a
// workspace change inspector, decoupled from the projects package.
type WorkspaceFileChange struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	Staged    bool   `json:"staged,omitempty"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Signature string `json:"signature,omitempty"`
}

// WorkspaceChangeSummary summarizes current workspace changes for a project or worktree.
type WorkspaceChangeSummary struct {
	IsGit bool                  `json:"isGit"`
	Files []WorkspaceFileChange `json:"files"`
}

// WorkspaceChangeInspector inspects uncommitted workspace changes for a project/worktree.
type WorkspaceChangeInspector func(ctx context.Context, projectID, worktreeID uint) (WorkspaceChangeSummary, error)

// ProgressStepSummary is the compact step descriptor carried inside TurnProgress SSE frames.
type ProgressStepSummary struct {
	ID         string            `json:"id"`
	Kind       string            `json:"kind"`
	Action     agents.ToolAction `json:"action,omitempty"`
	ToolName   string            `json:"toolName,omitempty"`
	Target     string            `json:"target,omitempty"`
	Status     string            `json:"status"`
	DurationMs int64             `json:"durationMs,omitempty"`
}

// ProgressStep is the full on-demand step descriptor returned by the turn activity API.
type ProgressStep struct {
	ID            string            `json:"id"`
	Kind          string            `json:"kind"`
	Action        agents.ToolAction `json:"action,omitempty"`
	ToolName      string            `json:"toolName,omitempty"`
	CallID        string            `json:"callId,omitempty"`
	Target        string            `json:"target,omitempty"`
	Status        string            `json:"status"`
	InputPreview  string            `json:"inputPreview,omitempty"`
	OutputPreview string            `json:"outputPreview,omitempty"`
	Diffs         []agents.FileDiff `json:"diffs,omitempty"`
	StartedAt     time.Time         `json:"startedAt,omitempty"`
	DurationMs    int64             `json:"durationMs,omitempty"`
}

// TurnProgress is the high-SNR semantic progress digest emitted on SSE.
type TurnProgress struct {
	SessionID      string                `json:"sessionId"`
	TurnID         string                `json:"turnId"`
	Phase          agents.TurnPhase      `json:"phase"`
	PhaseLabel     string                `json:"phaseLabel"`
	CurrentAction  agents.ToolAction     `json:"currentAction,omitempty"`
	TotalSteps     int                   `json:"totalSteps"`
	CompletedSteps int                   `json:"completedSteps"`
	ElapsedMs      int64                 `json:"elapsedMs"`
	RecentSteps    []ProgressStepSummary `json:"recentSteps,omitempty"`
}

// TurnFileChange describes one file modified during a turn.
type TurnFileChange struct {
	Path          string `json:"path"`
	Status        string `json:"status"`
	Additions     int    `json:"additions"`
	Deletions     int    `json:"deletions"`
	TouchedInTurn bool   `json:"touchedInTurn"`
}

// TurnChangeSet summarizes code changes produced during a single turn.
type TurnChangeSet struct {
	SessionID      string           `json:"sessionId"`
	TurnID         string           `json:"turnId"`
	WorktreeID     uint             `json:"worktreeId,omitempty"`
	IsGit          bool             `json:"isGit"`
	Files          []TurnFileChange `json:"files"`
	TotalAdditions int              `json:"totalAdditions"`
	TotalDeletions int              `json:"totalDeletions"`
}

// InFlightMessage captures the server-projected assistant message state for
// instant hydration upon initial subscribe or reconnect.
type InFlightMessage struct {
	Role      string               `json:"role"`
	Text      string               `json:"text"`
	Streaming bool                 `json:"streaming"`
	Sequence  uint64               `json:"sequence"`
	Model     *agents.MessageModel `json:"model,omitempty"`
}

// TurnSnapshot is the projected state of a session's active (or latest) turn
// attached to SubscriptionSnapshot.
type TurnSnapshot struct {
	TurnID          string           `json:"turnId"`
	Phase           agents.TurnPhase `json:"phase"`
	InFlightMessage *InFlightMessage `json:"inFlightMessage,omitempty"`
	Progress        *TurnProgress    `json:"progress,omitempty"`
	Changes         *TurnChangeSet   `json:"changes,omitempty"`
}

// TurnActivityResponse is returned by GET .../turns/activity for on-demand drilldown.
type TurnActivityResponse struct {
	TurnID     string             `json:"turnId"`
	Phase      agents.TurnPhase   `json:"phase"`
	Outcome    agents.TurnOutcome `json:"outcome,omitempty"`
	StartedAt  time.Time          `json:"startedAt,omitempty"`
	DurationMs int64              `json:"durationMs"`
	Steps      []ProgressStep     `json:"steps"`
	Changes    *TurnChangeSet     `json:"changes,omitempty"`
	Source     string             `json:"source"` // "live" | "history"
}

type sessionMeta struct {
	sessionID       string
	projectID       uint
	worktreeID      uint
	instanceID      string
	backend         agents.BackendID
	nativeSessionID string
}

type projectedTurn struct {
	turnID        string
	phase         agents.TurnPhase
	outcome       agents.TurnOutcome
	startedAt     time.Time
	updatedAt     time.Time
	phaseLabel    string
	currentAction agents.ToolAction
	steps         []ProgressStep
	callIndex     map[string]int // callID -> index in steps
	inFlight      *InFlightMessage
	baseline      map[string]WorkspaceFileChange
	touchedFiles  map[string]TurnFileChange
	changes       *TurnChangeSet
	hasEdits      bool
	lastProgEmit  time.Time
	lastChgEmit   time.Time
}

type sessionProjectionState struct {
	meta  sessionMeta
	turns []*projectedTurn // chronological, capped at maxRetainedTurnsPerSession
}

type instanceSessionLister interface {
	ListByInstance(instanceID string) ([]database.AgentSession, error)
}

type projectionWatch struct {
	gen    uint64
	cancel context.CancelFunc
}

// TurnProjection subscribes to instance event streams in memory and projects
// high-SNR turn progress, in-flight message buffers, and turn-level file change sets.
type TurnProjection struct {
	service *Service

	mu         sync.Mutex
	watchSeq   uint64
	watching   map[string]projectionWatch // instanceID -> watch handle
	sessions   map[string]*sessionProjectionState
	nativeKeys map[string]string // instanceID|nativeSessionID -> platform sessionID
}

func newTurnProjection(svc *Service) *TurnProjection {
	return &TurnProjection{
		service:    svc,
		watching:   make(map[string]projectionWatch),
		sessions:   make(map[string]*sessionProjectionState),
		nativeKeys: make(map[string]string),
	}
}

func nativeProjectionKey(instanceID, nativeID string) string {
	return instanceID + "|" + nativeID
}

// RegisterSession indexes a session so incoming instance events route to its projection.
func (p *TurnProjection) RegisterSession(meta sessionMeta) {
	if p == nil || meta.sessionID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	state, ok := p.sessions[meta.sessionID]
	if !ok {
		state = &sessionProjectionState{meta: meta}
		p.sessions[meta.sessionID] = state
	} else {
		if state.meta.nativeSessionID != "" && state.meta.nativeSessionID != meta.nativeSessionID {
			delete(p.nativeKeys, nativeProjectionKey(state.meta.instanceID, state.meta.nativeSessionID))
		}
		state.meta = meta
	}
	if meta.instanceID != "" && meta.nativeSessionID != "" {
		p.nativeKeys[nativeProjectionKey(meta.instanceID, meta.nativeSessionID)] = meta.sessionID
	}
}

// RebindNativeSession updates the native session mapping for a pending session.
func (p *TurnProjection) RebindNativeSession(sessionID, nativeSessionID string) {
	if p == nil || sessionID == "" || nativeSessionID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	state, ok := p.sessions[sessionID]
	if !ok {
		return
	}
	if state.meta.nativeSessionID != "" && state.meta.nativeSessionID != nativeSessionID {
		delete(p.nativeKeys, nativeProjectionKey(state.meta.instanceID, state.meta.nativeSessionID))
	}
	state.meta.nativeSessionID = nativeSessionID
	if state.meta.instanceID != "" {
		p.nativeKeys[nativeProjectionKey(state.meta.instanceID, nativeSessionID)] = sessionID
	}
}

// ForgetSession removes in-memory projection state for a deleted session.
func (p *TurnProjection) ForgetSession(sessionID string) {
	if p == nil || sessionID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if state, ok := p.sessions[sessionID]; ok {
		if state.meta.instanceID != "" && state.meta.nativeSessionID != "" {
			delete(p.nativeKeys, nativeProjectionKey(state.meta.instanceID, state.meta.nativeSessionID))
		}
		delete(p.sessions, sessionID)
	}
}

// Ensure attaches a projection listener to an instance stream if not already active.
func (p *TurnProjection) Ensure(instanceID string) {
	if p == nil || instanceID == "" || p.service == nil || p.service.instances == nil {
		return
	}
	p.mu.Lock()
	if _, ok := p.watching[instanceID]; ok {
		p.mu.Unlock()
		return
	}
	p.watchSeq++
	gen := p.watchSeq
	ctx, cancel := context.WithCancel(context.Background())
	p.watching[instanceID] = projectionWatch{gen: gen, cancel: cancel}
	p.mu.Unlock()

	eventsCh, err := p.service.instances.Subscribe(ctx, instanceID)
	if err != nil {
		cancel()
		p.mu.Lock()
		if cur, ok := p.watching[instanceID]; ok && cur.gen == gen {
			delete(p.watching, instanceID)
		}
		p.mu.Unlock()
		return
	}
	go p.consume(ctx, instanceID, gen, eventsCh)
}

// Close cancels all instance projection subscriptions.
func (p *TurnProjection) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(p.watching))
	for _, w := range p.watching {
		cancels = append(cancels, w.cancel)
	}
	p.watching = make(map[string]projectionWatch)
	p.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
}

func (p *TurnProjection) consume(ctx context.Context, instanceID string, gen uint64, ch <-chan agents.NormalizedEvent) {
	defer func() {
		p.mu.Lock()
		if cur, ok := p.watching[instanceID]; ok && cur.gen == gen {
			delete(p.watching, instanceID)
		}
		p.mu.Unlock()
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			p.applyEvent(instanceID, ev)
		}
	}
}

func (p *TurnProjection) resolveSessionState(instanceID, nativeSessionID string) *sessionProjectionState {
	if nativeSessionID == "" {
		return nil
	}
	p.mu.Lock()
	if sid, ok := p.nativeKeys[nativeProjectionKey(instanceID, nativeSessionID)]; ok {
		state := p.sessions[sid]
		p.mu.Unlock()
		return state
	}
	p.mu.Unlock()

	// Fallback: inspect persisted sessions for this instance.
	if p.service != nil {
		if lister, ok := p.service.store.(instanceSessionLister); ok {
			if rows, err := lister.ListByInstance(instanceID); err == nil {
				for _, row := range rows {
					if row.NativeSessionID == nativeSessionID {
						p.RegisterSession(sessionMeta{
							sessionID:       row.ID,
							projectID:       row.ProjectID,
							worktreeID:      row.WorktreeID,
							instanceID:      row.InstanceID,
							backend:         agents.BackendID(row.Backend),
							nativeSessionID: row.NativeSessionID,
						})
						p.mu.Lock()
						state := p.sessions[row.ID]
						p.mu.Unlock()
						return state
					}
				}
			}
		}
	}
	return nil
}

func (p *TurnProjection) applyEvent(instanceID string, ev agents.NormalizedEvent) {
	state := p.resolveSessionState(instanceID, ev.SessionID)
	if state == nil {
		return
	}

	p.mu.Lock()
	stateMeta := state.meta
	p.mu.Unlock()
	if p.service != nil && p.service.historyRecorder != nil {
		p.service.historyRecorder.RecordEvent(stateMeta, ev)
	}

	now := ev.Timestamp
	if now.IsZero() {
		now = time.Now().UTC()
	}

	switch ev.Type {
	case agents.EventTurn:
		if ev.Turn == nil {
			return
		}
		if ev.Turn.Phase == agents.TurnStarted {
			baseline := p.captureWorkspaceBaseline(state.meta.projectID, state.meta.worktreeID)
			p.mu.Lock()
			turn := &projectedTurn{
				turnID:       ev.Turn.ID,
				phase:        agents.TurnStarted,
				startedAt:    now,
				updatedAt:    now,
				phaseLabel:   "正在思考...",
				callIndex:    make(map[string]int),
				baseline:     baseline,
				touchedFiles: make(map[string]TurnFileChange),
			}
			state.appendTurn(turn)
			prog := buildTurnProgress(state.meta.sessionID, turn, now)
			turn.lastProgEmit = time.Now()
			p.mu.Unlock()
			p.broadcast(state.meta.sessionID, "turn_progress", prog)
			return
		}

		// TurnEnded
		p.mu.Lock()
		turn := state.activeOrLatestTurn()
		if turn == nil {
			p.mu.Unlock()
			return
		}
		turn.phase = agents.TurnEnded
		turn.outcome = ev.Turn.Outcome
		turn.updatedAt = now
		for i := range turn.steps {
			if turn.steps[i].Status == "running" {
				if ev.Turn.Outcome == agents.TurnFailed {
					turn.steps[i].Status = "error"
				} else {
					turn.steps[i].Status = "done"
				}
				if !turn.steps[i].StartedAt.IsZero() {
					turn.steps[i].DurationMs = maxInt64(0, now.Sub(turn.steps[i].StartedAt).Milliseconds())
				}
			}
		}
		if turn.inFlight != nil {
			turn.inFlight.Streaming = false
		}
		turn.phaseLabel = turnEndedLabel(ev.Turn.Outcome)
		turn.currentAction = ""
		prog := buildTurnProgress(state.meta.sessionID, turn, now)
		meta := state.meta
		baseline := copyBaseline(turn.baseline)
		touched := copyTouched(turn.touchedFiles)
		shouldCheckChanges := turn.hasEdits || len(touched) > 0 || p.hasWorkspaceInspector()
		turnID := turn.turnID
		p.mu.Unlock()

		p.broadcast(meta.sessionID, "turn_progress", prog)
		if shouldCheckChanges {
			changes := p.computeTurnChanges(meta, turnID, baseline, touched)
			p.mu.Lock()
			if t := state.findTurn(turnID); t != nil {
				t.changes = changes
			}
			p.mu.Unlock()
			if changes != nil && len(changes.Files) > 0 {
				p.broadcast(meta.sessionID, "turn_changes", changes)
			}
		}

	case agents.EventMessage:
		if ev.Message == nil {
			return
		}
		p.mu.Lock()
		if ev.Message.Role == "user" {
			if turn := state.activeOrLatestTurn(); turn != nil && turn.phase == agents.TurnStarted {
				turn.inFlight = nil
			}
			p.mu.Unlock()
			return
		}
		if ev.Message.Role != "assistant" {
			p.mu.Unlock()
			return
		}
		turn := state.ensureRunningTurn(now)
		if turn.inFlight == nil {
			turn.inFlight = &InFlightMessage{Role: "assistant"}
		}
		if ev.Message.Final {
			if ev.Message.Text != "" {
				turn.inFlight.Text = ev.Message.Text
			}
			turn.inFlight.Streaming = false
		} else {
			if !turn.inFlight.Streaming {
				turn.inFlight.Text = ev.Message.Text
				turn.inFlight.Streaming = true
			} else {
				turn.inFlight.Text += ev.Message.Text
			}
		}
		turn.inFlight.Sequence = ev.Sequence
		if ev.Message.Model != nil {
			turn.inFlight.Model = ev.Message.Model
		}
		turn.updatedAt = now
		var prog *TurnProgress
		if !ev.Message.Final && (turn.phaseLabel == "" || turn.phaseLabel == "正在思考...") {
			turn.phaseLabel = "正在生成回复..."
			turn.currentAction = ""
			if time.Since(turn.lastProgEmit) >= progressThrottleInterval {
				pVal := buildTurnProgress(state.meta.sessionID, turn, now)
				prog = &pVal
				turn.lastProgEmit = time.Now()
			}
		}
		p.mu.Unlock()
		if prog != nil {
			p.broadcast(state.meta.sessionID, "turn_progress", *prog)
		}

	case agents.EventThinking:
		if ev.Thinking == nil {
			return
		}
		p.mu.Lock()
		turn := state.ensureRunningTurn(now)
		turn.updatedAt = now
		turn.updateThinkingStep(ev.Thinking.Text, ev.Thinking.Final, ev.Thinking.DurationMs, now)
		turn.phaseLabel = "正在思考..."
		turn.currentAction = ""
		var prog *TurnProgress
		if ev.Thinking.Final || time.Since(turn.lastProgEmit) >= progressThrottleInterval {
			pVal := buildTurnProgress(state.meta.sessionID, turn, now)
			prog = &pVal
			turn.lastProgEmit = time.Now()
		}
		p.mu.Unlock()
		if prog != nil {
			p.broadcast(state.meta.sessionID, "turn_progress", *prog)
		}

	case agents.EventToolCall:
		if ev.ToolCall == nil {
			return
		}
		action := agents.ClassifyTool(ev.ToolCall.Name)
		target := agents.ExtractToolTarget(ev.ToolCall.Name, ev.ToolCall.Input)
		label := formatToolPhaseLabel(action, ev.ToolCall.Name, target)

		p.mu.Lock()
		turn := state.ensureRunningTurn(now)
		turn.updatedAt = now
		turn.appendToolCallStep(ev.ToolCall, action, target, now)
		turn.phaseLabel = label
		turn.currentAction = action
		if action == agents.ActionEdit || action == agents.ActionCommand {
			turn.hasEdits = true
		}
		if action == agents.ActionEdit && target != "" {
			turn.recordTouchedPath(target, "modified", 0, 0)
		}
		prog := buildTurnProgress(state.meta.sessionID, turn, now)
		turn.lastProgEmit = time.Now()
		p.mu.Unlock()

		p.broadcast(state.meta.sessionID, "turn_progress", prog)

	case agents.EventToolResult:
		if ev.ToolResult == nil {
			return
		}
		metaDiffs := agents.ParseToolResultMetadata(ev.ToolResult.Metadata)

		p.mu.Lock()
		turn := state.ensureRunningTurn(now)
		turn.updatedAt = now
		matchedAction := turn.completeToolStep(ev.ToolResult, metaDiffs, now)
		if metaDiffs != nil {
			for _, fd := range metaDiffs.Files {
				if fd.File != "" {
					turn.hasEdits = true
					turn.recordTouchedPath(fd.File, fd.Status, fd.Additions, fd.Deletions)
				}
			}
		}
		var prog *TurnProgress
		if time.Since(turn.lastProgEmit) >= progressThrottleInterval || ev.ToolResult.IsError {
			pVal := buildTurnProgress(state.meta.sessionID, turn, now)
			prog = &pVal
			turn.lastProgEmit = time.Now()
		}
		shouldEmitChanges := (matchedAction == agents.ActionEdit || (metaDiffs != nil && len(metaDiffs.Files) > 0)) &&
			time.Since(turn.lastChgEmit) >= changesThrottleInterval
		if shouldEmitChanges {
			turn.lastChgEmit = time.Now()
		}
		meta := state.meta
		turnID := turn.turnID
		baseline := copyBaseline(turn.baseline)
		touched := copyTouched(turn.touchedFiles)
		p.mu.Unlock()

		if prog != nil {
			p.broadcast(meta.sessionID, "turn_progress", *prog)
		}
		if shouldEmitChanges {
			changes := p.computeTurnChanges(meta, turnID, baseline, touched)
			p.mu.Lock()
			if t := state.findTurn(turnID); t != nil {
				t.changes = changes
			}
			p.mu.Unlock()
			if changes != nil && len(changes.Files) > 0 {
				p.broadcast(meta.sessionID, "turn_changes", changes)
			}
		}
	}
}

// Snapshot returns the current active (or latest) turn projection snapshot for a session.
func (p *TurnProjection) Snapshot(sessionID string) *TurnSnapshot {
	if p == nil || sessionID == "" {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	state, ok := p.sessions[sessionID]
	if !ok || len(state.turns) == 0 {
		return nil
	}
	turn := state.turns[len(state.turns)-1]
	now := time.Now().UTC()
	prog := buildTurnProgress(sessionID, turn, now)

	snap := &TurnSnapshot{
		TurnID:   turn.turnID,
		Phase:    turn.phase,
		Progress: &prog,
	}
	if turn.inFlight != nil && (turn.inFlight.Text != "" || turn.inFlight.Streaming) {
		copied := *turn.inFlight
		snap.InFlightMessage = &copied
	}
	snap.Changes = cloneTurnChangeSet(turn.changes)
	return snap
}

func cloneTurnChangeSet(src *TurnChangeSet) *TurnChangeSet {
	if src == nil {
		return nil
	}
	copied := *src
	copied.Files = make([]TurnFileChange, len(src.Files))
	copy(copied.Files, src.Files)
	return &copied
}

// Activity returns the full step timeline of the requested turn (or latest turn when turnID is empty)
// from the live in-memory projection if retained.
func (p *TurnProjection) Activity(sessionID, turnID string) (*TurnActivityResponse, bool) {
	if p == nil || sessionID == "" {
		return nil, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	state, ok := p.sessions[sessionID]
	if !ok || len(state.turns) == 0 {
		return nil, false
	}
	var turn *projectedTurn
	if turnID == "" {
		turn = state.turns[len(state.turns)-1]
	} else {
		turn = state.findTurn(turnID)
	}
	if turn == nil {
		return nil, false
	}
	endAt := turn.updatedAt
	if turn.phase == agents.TurnStarted {
		endAt = time.Now().UTC()
	}
	durationMs := int64(0)
	if !turn.startedAt.IsZero() && !endAt.Before(turn.startedAt) {
		durationMs = endAt.Sub(turn.startedAt).Milliseconds()
	}
	steps := make([]ProgressStep, len(turn.steps))
	copy(steps, turn.steps)

	changesCopy := cloneTurnChangeSet(turn.changes)

	return &TurnActivityResponse{
		TurnID:     turn.turnID,
		Phase:      turn.phase,
		Outcome:    turn.outcome,
		StartedAt:  turn.startedAt,
		DurationMs: durationMs,
		Steps:      steps,
		Changes:    changesCopy,
		Source:     "live",
	}, true
}

// SummarizeHistoryToActivity converts replayed NormalizedEvents (from HistoryReader) into
// a TurnActivityResponse when a turn is no longer retained in live memory.
func SummarizeHistoryToActivity(evList []agents.NormalizedEvent, turnID string) TurnActivityResponse {
	var (
		steps      []ProgressStep
		callIndex  = make(map[string]int)
		startedAt  time.Time
		endedAt    time.Time
		targetTurn = turnID
		stepSeq    = 0
	)

	// Group events by trailing user message boundary so opening activity without a
	// live turnId focuses on the latest turn rather than the entire session transcript.
	startIdx := 0
	if targetTurn == "" {
		for i := len(evList) - 1; i >= 0; i-- {
			if evList[i].Type == agents.EventMessage && evList[i].Message != nil && evList[i].Message.Role == "user" {
				startIdx = i + 1
				break
			}
		}
	}

	for _, ev := range evList[startIdx:] {
		if !ev.Timestamp.IsZero() {
			if startedAt.IsZero() {
				startedAt = ev.Timestamp
			}
			endedAt = ev.Timestamp
		}
		switch ev.Type {
		case agents.EventThinking:
			if ev.Thinking == nil || strings.TrimSpace(ev.Thinking.Text) == "" {
				continue
			}
			stepSeq++
			steps = append(steps, ProgressStep{
				ID:            fmt.Sprintf("hist-thinking-%d", stepSeq),
				Kind:          "thinking",
				Target:        "思考过程",
				Status:        "done",
				OutputPreview: truncatePreview(ev.Thinking.Text, maxStepPreviewBytes),
				StartedAt:     ev.Timestamp,
			})
		case agents.EventToolCall:
			if ev.ToolCall == nil {
				continue
			}
			stepSeq++
			action := agents.ClassifyTool(ev.ToolCall.Name)
			target := agents.ExtractToolTarget(ev.ToolCall.Name, ev.ToolCall.Input)
			idx := len(steps)
			steps = append(steps, ProgressStep{
				ID:           fmt.Sprintf("hist-tool-%d", stepSeq),
				Kind:         "tool",
				Action:       action,
				ToolName:     ev.ToolCall.Name,
				CallID:       ev.ToolCall.CallID,
				Target:       target,
				Status:       "done",
				InputPreview: truncatePreview(string(ev.ToolCall.Input), maxStepPreviewBytes),
				StartedAt:    ev.Timestamp,
			})
			if ev.ToolCall.CallID != "" {
				callIndex[ev.ToolCall.CallID] = idx
			}
		case agents.EventToolResult:
			if ev.ToolResult == nil {
				continue
			}
			metaDiffs := agents.ParseToolResultMetadata(ev.ToolResult.Metadata)
			if idx, ok := callIndex[ev.ToolResult.CallID]; ok && idx >= 0 && idx < len(steps) {
				if ev.ToolResult.IsError {
					steps[idx].Status = "error"
				}
				steps[idx].OutputPreview = truncatePreview(ev.ToolResult.Output, maxStepPreviewBytes)
				if metaDiffs != nil && len(metaDiffs.Files) > 0 {
					steps[idx].Diffs = metaDiffs.Files
				}
			}
		}
	}

	if targetTurn == "" {
		targetTurn = "history-latest"
	}
	durationMs := int64(0)
	if !startedAt.IsZero() && !endedAt.Before(startedAt) {
		durationMs = endedAt.Sub(startedAt).Milliseconds()
	}
	if steps == nil {
		steps = []ProgressStep{}
	}
	return TurnActivityResponse{
		TurnID:     targetTurn,
		Phase:      agents.TurnEnded,
		Outcome:    agents.TurnCompleted,
		StartedAt:  startedAt,
		DurationMs: durationMs,
		Steps:      steps,
		Source:     "history",
	}
}

func (p *TurnProjection) hasWorkspaceInspector() bool {
	return p.service != nil && p.service.workspaceChanges != nil
}

func (p *TurnProjection) captureWorkspaceBaseline(projectID, worktreeID uint) map[string]WorkspaceFileChange {
	if !p.hasWorkspaceInspector() || projectID == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), workspaceInspectTimeout)
	defer cancel()
	summary, err := p.service.workspaceChanges(ctx, projectID, worktreeID)
	if err != nil || !summary.IsGit {
		return nil
	}
	baseline := make(map[string]WorkspaceFileChange, len(summary.Files))
	for _, f := range summary.Files {
		baseline[f.Path] = f
	}
	return baseline
}

func (p *TurnProjection) computeTurnChanges(
	meta sessionMeta,
	turnID string,
	baseline map[string]WorkspaceFileChange,
	touched map[string]TurnFileChange,
) *TurnChangeSet {
	result := &TurnChangeSet{
		SessionID:  meta.sessionID,
		TurnID:     turnID,
		WorktreeID: meta.worktreeID,
		Files:      []TurnFileChange{},
	}
	merged := make(map[string]TurnFileChange)

	if p.hasWorkspaceInspector() && meta.projectID != 0 {
		ctx, cancel := context.WithTimeout(context.Background(), workspaceInspectTimeout)
		summary, err := p.service.workspaceChanges(ctx, meta.projectID, meta.worktreeID)
		cancel()
		if err == nil && summary.IsGit {
			result.IsGit = true
			for _, f := range summary.Files {
				prev, existed := baseline[f.Path]
				_, explicitlyTouched := touched[f.Path]
				if !existed || prev.Signature != f.Signature || explicitlyTouched {
					merged[f.Path] = TurnFileChange{
						Path:          f.Path,
						Status:        f.Status,
						Additions:     f.Additions,
						Deletions:     f.Deletions,
						TouchedInTurn: true,
					}
				}
			}
		}
	}

	// Merge tool-level touched files (covers non-Git repos or files outside git numstat).
	workspaceRoot := p.resolveWorkspaceRoot(meta.projectID, meta.worktreeID)
	for rawPath, tf := range touched {
		clean := relativeToWorkspace(workspaceRoot, rawPath)
		if clean == "" {
			continue
		}
		if cur, exists := merged[clean]; exists {
			if cur.Additions == 0 && tf.Additions > 0 {
				cur.Additions = tf.Additions
			}
			if cur.Deletions == 0 && tf.Deletions > 0 {
				cur.Deletions = tf.Deletions
			}
			cur.TouchedInTurn = true
			merged[clean] = cur
			continue
		}
		if !result.IsGit {
			tf.Path = clean
			tf.TouchedInTurn = true
			merged[clean] = tf
		}
	}

	files := make([]TurnFileChange, 0, len(merged))
	for _, f := range merged {
		files = append(files, f)
		result.TotalAdditions += f.Additions
		result.TotalDeletions += f.Deletions
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].Path < files[j].Path
	})
	result.Files = files
	return result
}

func normalizeTouchedPath(raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return ""
	}
	return filepath.ToSlash(clean)
}

func (p *TurnProjection) resolveWorkspaceRoot(projectID, worktreeID uint) string {
	if p.service == nil || p.service.projects == nil || projectID == 0 {
		return ""
	}
	var (
		dir string
		err error
	)
	if worktreeID > 0 {
		dir, err = p.service.projects.ResolveWorktreeDirectory(projectID, worktreeID)
	} else {
		dir, err = p.service.projects.ResolveDirectory(projectID)
	}
	if err != nil {
		return ""
	}
	return filepath.Clean(dir)
}

func relativeToWorkspace(workspaceRoot, raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return ""
	}
	if workspaceRoot != "" && filepath.IsAbs(clean) {
		if rel, err := filepath.Rel(workspaceRoot, filepath.Clean(clean)); err == nil {
			if rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return filepath.ToSlash(rel)
			}
		}
	}
	return filepath.ToSlash(clean)
}

func (p *TurnProjection) broadcast(sessionID, eventType string, payload any) {
	if p.service == nil || p.service.eventsMgr == nil || sessionID == "" {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	p.service.eventsMgr.Broadcast(events.EventEnvelope{
		Channel:   events.ChannelSessions,
		TargetID:  sessionID,
		EventType: eventType,
		Timestamp: events.NowMillis(),
		Payload:   raw,
	})
}

func (s *sessionProjectionState) appendTurn(t *projectedTurn) {
	s.turns = append(s.turns, t)
	if len(s.turns) > maxRetainedTurnsPerSession {
		s.turns = s.turns[len(s.turns)-maxRetainedTurnsPerSession:]
	}
}

func (s *sessionProjectionState) activeOrLatestTurn() *projectedTurn {
	if len(s.turns) == 0 {
		return nil
	}
	return s.turns[len(s.turns)-1]
}

func (s *sessionProjectionState) ensureRunningTurn(now time.Time) *projectedTurn {
	if t := s.activeOrLatestTurn(); t != nil && t.phase == agents.TurnStarted {
		return t
	}
	t := &projectedTurn{
		turnID:       fmt.Sprintf("live-%d", now.UnixNano()),
		phase:        agents.TurnStarted,
		startedAt:    now,
		updatedAt:    now,
		phaseLabel:   "正在执行...",
		callIndex:    make(map[string]int),
		touchedFiles: make(map[string]TurnFileChange),
	}
	s.appendTurn(t)
	return t
}

func (s *sessionProjectionState) findTurn(turnID string) *projectedTurn {
	for i := len(s.turns) - 1; i >= 0; i-- {
		if s.turns[i].turnID == turnID {
			return s.turns[i]
		}
	}
	return nil
}

func (t *projectedTurn) updateThinkingStep(text string, final bool, durationMs int64, now time.Time) {
	if len(t.steps) > 0 {
		last := &t.steps[len(t.steps)-1]
		if last.Kind == "thinking" && last.Status == "running" {
			if final {
				if text != "" {
					last.OutputPreview = truncatePreview(text, maxStepPreviewBytes)
				}
				last.Status = "done"
				if durationMs > 0 {
					last.DurationMs = durationMs
				} else if !last.StartedAt.IsZero() {
					last.DurationMs = maxInt64(0, now.Sub(last.StartedAt).Milliseconds())
				}
			} else if text != "" {
				last.OutputPreview = truncatePreview(last.OutputPreview+text, maxStepPreviewBytes)
			}
			return
		}
	}
	if text == "" {
		return
	}
	if len(t.steps) >= maxStepsPerTurn {
		return
	}
	status := "running"
	if final {
		status = "done"
	}
	t.steps = append(t.steps, ProgressStep{
		ID:            fmt.Sprintf("%s-s%d", t.turnID, len(t.steps)+1),
		Kind:          "thinking",
		Target:        "思考过程",
		Status:        status,
		DurationMs:    durationMs,
		OutputPreview: truncatePreview(text, maxStepPreviewBytes),
		StartedAt:     now,
	})
}

func (t *projectedTurn) appendToolCallStep(tc *agents.ToolCallPayload, action agents.ToolAction, target string, now time.Time) {
	// Close any still-running thinking step when a tool call begins.
	if len(t.steps) > 0 {
		last := &t.steps[len(t.steps)-1]
		if last.Kind == "thinking" && last.Status == "running" {
			last.Status = "done"
			if !last.StartedAt.IsZero() {
				last.DurationMs = maxInt64(0, now.Sub(last.StartedAt).Milliseconds())
			}
		}
	}
	if len(t.steps) >= maxStepsPerTurn {
		return
	}
	idx := len(t.steps)
	t.steps = append(t.steps, ProgressStep{
		ID:           fmt.Sprintf("%s-s%d", t.turnID, idx+1),
		Kind:         "tool",
		Action:       action,
		ToolName:     tc.Name,
		CallID:       tc.CallID,
		Target:       target,
		Status:       "running",
		InputPreview: truncatePreview(string(tc.Input), maxStepPreviewBytes),
		StartedAt:    now,
	})
	if tc.CallID != "" {
		t.callIndex[tc.CallID] = idx
	}
}

func (t *projectedTurn) completeToolStep(tr *agents.ToolResultPayload, diffs *agents.ToolResultMetadata, now time.Time) agents.ToolAction {
	idx := -1
	if tr.CallID != "" {
		if found, ok := t.callIndex[tr.CallID]; ok {
			idx = found
		}
	}
	if idx < 0 {
		for i := len(t.steps) - 1; i >= 0; i-- {
			if t.steps[i].Kind == "tool" && t.steps[i].Status == "running" {
				idx = i
				break
			}
		}
	}
	if idx < 0 || idx >= len(t.steps) {
		return ""
	}
	step := &t.steps[idx]
	if tr.IsError {
		step.Status = "error"
	} else {
		step.Status = "done"
	}
	step.OutputPreview = truncatePreview(tr.Output, maxStepPreviewBytes)
	if diffs != nil && len(diffs.Files) > 0 {
		step.Diffs = diffs.Files
	}
	if !step.StartedAt.IsZero() {
		step.DurationMs = maxInt64(0, now.Sub(step.StartedAt).Milliseconds())
	}
	return step.Action
}

func (t *projectedTurn) recordTouchedPath(path, status string, additions, deletions int) {
	clean := normalizeTouchedPath(path)
	if clean == "" {
		return
	}
	if status == "" {
		status = "modified"
	}
	cur := t.touchedFiles[clean]
	cur.Path = clean
	cur.Status = status
	if additions > 0 {
		cur.Additions += additions
	}
	if deletions > 0 {
		cur.Deletions += deletions
	}
	cur.TouchedInTurn = true
	t.touchedFiles[clean] = cur
}

func buildTurnProgress(sessionID string, turn *projectedTurn, now time.Time) TurnProgress {
	completed := 0
	for _, s := range turn.steps {
		if s.Status == "done" || s.Status == "error" {
			completed++
		}
	}
	elapsed := int64(0)
	if !turn.startedAt.IsZero() {
		refEnd := now
		if turn.phase == agents.TurnEnded && !turn.updatedAt.IsZero() {
			refEnd = turn.updatedAt
		}
		if !refEnd.Before(turn.startedAt) {
			elapsed = refEnd.Sub(turn.startedAt).Milliseconds()
		}
	}

	const maxRecent = 5
	start := 0
	if len(turn.steps) > maxRecent {
		start = len(turn.steps) - maxRecent
	}
	recent := make([]ProgressStepSummary, 0, len(turn.steps)-start)
	for _, s := range turn.steps[start:] {
		recent = append(recent, ProgressStepSummary{
			ID:         s.ID,
			Kind:       s.Kind,
			Action:     s.Action,
			ToolName:   s.ToolName,
			Target:     s.Target,
			Status:     s.Status,
			DurationMs: s.DurationMs,
		})
	}

	return TurnProgress{
		SessionID:      sessionID,
		TurnID:         turn.turnID,
		Phase:          turn.phase,
		PhaseLabel:     turn.phaseLabel,
		CurrentAction:  turn.currentAction,
		TotalSteps:     len(turn.steps),
		CompletedSteps: completed,
		ElapsedMs:      elapsed,
		RecentSteps:    recent,
	}
}

func formatToolPhaseLabel(action agents.ToolAction, name, target string) string {
	verb := "调用 " + name
	switch action {
	case agents.ActionRead:
		verb = "读取"
	case agents.ActionEdit:
		verb = "修改"
	case agents.ActionCommand:
		verb = "执行"
	case agents.ActionSearch:
		verb = "搜索"
	case agents.ActionFetch:
		verb = "获取"
	case agents.ActionSubagent:
		verb = "子任务"
	case agents.ActionSkill:
		verb = "加载技能"
	case agents.ActionQuestion:
		verb = "等待确认"
	}
	if target != "" {
		return verb + " " + target
	}
	return verb
}

func turnEndedLabel(outcome agents.TurnOutcome) string {
	switch outcome {
	case agents.TurnCancelled:
		return "已中断"
	case agents.TurnFailed:
		return "执行失败"
	default:
		return "已完成"
	}
}

func truncatePreview(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes <= 32 {
		return s[:maxBytes]
	}
	return s[:maxBytes-14] + "\n…(已截断)"
}

func copyBaseline(in map[string]WorkspaceFileChange) map[string]WorkspaceFileChange {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]WorkspaceFileChange, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func copyTouched(in map[string]TurnFileChange) map[string]TurnFileChange {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]TurnFileChange, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
