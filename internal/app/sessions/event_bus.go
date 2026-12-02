package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"devplatform/internal/app/events"
	"devplatform/internal/app/instances"
	"devplatform/internal/core/agents"
)

const (
	defaultBusGCTTL    = 60 * time.Second
	defaultBusBufSize  = 512
	heartbeatInterval  = 15 * time.Second
	deltaCoalesceDelay = 25 * time.Millisecond
	detailSummary      = "summary"
	detailFull         = "full"
)

var errSlowClient = errors.New("sessions: subscriber too slow to keep up")

// SubscriptionSnapshot captures the turn state and pending interactions of a session
// at the moment it is subscribed to an event bus.
type SubscriptionSnapshot struct {
	SessionID    string              `json:"sessionId"`
	Turn         *agents.TurnPayload `json:"turn"`
	Interactions interactionSnapshot `json:"interactions"`
	Resync       bool                `json:"resync"`
	ActiveTurn   *TurnSnapshot       `json:"activeTurn,omitempty"`
}

// busSessionSub tracks one session attached to a client bus.
type busSessionSub struct {
	projectID       uint
	sessionID       string
	nativeSessionID string
	instanceID      string
	backend         agents.BackendID
	detailMode      string
	questionCalls   map[string]struct{}
	// replayWatermark is the highest sequence a SubscribeSession replay
	// delivered for this session. Live forwarding skips events at or below
	// it so the ring replay is the sole delivery of that range — otherwise
	// a frame already queued on the bus and the same frame replayed after a
	// re-subscribe would render twice.
	replayWatermark uint64
}

// busInstanceSub manages the instance-level event channel shared by all sessions
// of that instance attached to the same bus.
type busInstanceSub struct {
	instanceID string
	cancel     context.CancelFunc
	sessions   map[string]*busSessionSub
}

// busEnvelope carries an SSE event to be framed and sent.
type busEnvelope struct {
	id        uint64
	eventType string
	data      []byte
}

// ClientBus is an event pipeline for a single client (identified by UUID).
type ClientBus struct {
	id         string
	mgr        *EventBusManager
	mu         sync.Mutex
	sessions   map[string]*busSessionSub  // key: sessionID
	instances  map[string]*busInstanceSub // key: instanceID
	out        chan busEnvelope
	active     bool
	gcTimer    *time.Timer
	connID     uint64
	connCancel context.CancelFunc
}

// EventBusManager manages all active client event buses.
type EventBusManager struct {
	mu        sync.RWMutex
	buses     map[string]*ClientBus
	service   *Service
	eventsMgr *events.Manager
	gcTTL     time.Duration
	bufSize   int
}

// NewEventBusManager creates a new event bus manager.
func NewEventBusManager(service *Service) *EventBusManager {
	return &EventBusManager{
		buses:   make(map[string]*ClientBus),
		service: service,
		gcTTL:   defaultBusGCTTL,
		bufSize: defaultBusBufSize,
	}
}

// GetOrCreate retrieves an existing ClientBus or creates a new one.
func (m *EventBusManager) GetOrCreate(uuid string) *ClientBus {
	m.mu.Lock()
	defer m.mu.Unlock()

	bus, ok := m.buses[uuid]
	if !ok {
		bus = &ClientBus{
			id:        uuid,
			mgr:       m,
			sessions:  make(map[string]*busSessionSub),
			instances: make(map[string]*busInstanceSub),
			out:       make(chan busEnvelope, m.bufSize),
		}
		m.buses[uuid] = bus
	}
	return bus
}

// RemoveBus closes and removes an event bus by UUID.
func (m *EventBusManager) RemoveBus(uuid string) {
	m.mu.Lock()
	bus, ok := m.buses[uuid]
	delete(m.buses, uuid)
	m.mu.Unlock()

	if ok {
		bus.close()
	}
}

// close tears down all subscriptions and channels of the bus.
func (b *ClientBus) close() {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.gcTimer != nil {
		b.gcTimer.Stop()
		b.gcTimer = nil
	}
	if b.connCancel != nil {
		b.connCancel()
		b.connCancel = nil
	}
	for _, instSub := range b.instances {
		if instSub.cancel != nil {
			instSub.cancel()
		}
	}
	b.instances = make(map[string]*busInstanceSub)
	b.sessions = make(map[string]*busSessionSub)
}

// onConnect is invoked when a client establishes or re-establishes an SSE connection.
// It assigns a new monotonic connID, cancels any previous connection to displace it,
// migrates unread messages to a fresh channel so the old connection cannot interleave
// or consume events, and returns the current connID and delivery channel.
func (b *ClientBus) onConnect(cancel context.CancelFunc) (uint64, chan busEnvelope) {
	var oldCancel context.CancelFunc
	var myConnID uint64
	var newOut chan busEnvelope

	b.mu.Lock()
	if b.gcTimer != nil {
		b.gcTimer.Stop()
		b.gcTimer = nil
	}

	b.connID++
	myConnID = b.connID
	oldCancel = b.connCancel
	b.connCancel = cancel
	b.active = true

	oldOut := b.out
	bufSize := b.mgr.bufSize
	if bufSize <= 0 {
		bufSize = defaultBusBufSize
	}
	newOut = make(chan busEnvelope, bufSize)
	if oldOut != nil {
	drainLoop:
		for {
			select {
			case env := <-oldOut:
				select {
				case newOut <- env:
				default:
					break drainLoop
				}
			default:
				break drainLoop
			}
		}
	}
	b.out = newOut
	b.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}

	return myConnID, newOut
}

// onDisconnect is invoked when an SSE connection drops.
func (b *ClientBus) onDisconnect(connID uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()

	// If this connection has already been displaced by a newer connection,
	// do not alter active status or schedule GC.
	if b.connID != connID {
		return
	}

	b.active = false
	b.connCancel = nil
	if b.gcTimer != nil {
		b.gcTimer.Stop()
	}
	// Start GC timer to clean up after grace period if client does not reconnect.
	uuid := b.id
	mgr := b.mgr
	ttl := mgr.gcTTL
	b.gcTimer = time.AfterFunc(ttl, func() {
		mgr.RemoveBus(uuid)
	})
}

// SubscribeSession attaches a session to the client bus using default summary mode.
func (m *EventBusManager) SubscribeSession(ctx context.Context, uuid string, projectID uint, sessionID string, lastEventID uint64) (*SubscriptionSnapshot, error) {
	return m.SubscribeSessionWithDetail(ctx, uuid, projectID, sessionID, lastEventID, detailSummary)
}

// SubscribeSessionWithDetail attaches a session to the client bus with the requested
// detail level ("summary" or "full") and returns its current snapshot.
func (m *EventBusManager) SubscribeSessionWithDetail(ctx context.Context, uuid string, projectID uint, sessionID string, lastEventID uint64, detailMode string) (*SubscriptionSnapshot, error) {
	if detailMode != detailFull {
		detailMode = detailSummary
	}
	row, err := m.service.loadScoped(projectID, sessionID)
	if err != nil {
		return nil, err
	}
	if row.Status == string(SessionStopped) {
		return nil, fmt.Errorf("%w: session is stopped", ErrInvalidRequest)
	}

	inst, err := m.service.scopedInstance(projectID, row.InstanceID)
	if err != nil {
		return nil, err
	}
	if !instanceRunnable(inst) {
		return nil, fmt.Errorf("%w: %s is %s", instances.ErrInstanceNotRunning, inst.ID, inst.Status)
	}
	if !m.service.capabilities(inst.Backend).Streaming {
		return nil, fmt.Errorf("%w: streaming", ErrUnsupportedCapability)
	}

	m.service.registerProjectionRow(row)
	if m.service.projection != nil {
		m.service.projection.Ensure(row.InstanceID)
	}

	bus := m.GetOrCreate(uuid)

	bus.mu.Lock()
	defer bus.mu.Unlock()

	// 1. Check if instance is already subscribed for this bus.
	instSub, ok := bus.instances[row.InstanceID]
	if !ok {
		subCtx, cancel := context.WithCancel(context.Background())
		events, err := m.service.instances.Subscribe(subCtx, row.InstanceID)
		if err != nil {
			cancel()
			return nil, err
		}

		instSub = &busInstanceSub{
			instanceID: row.InstanceID,
			cancel:     cancel,
			sessions:   make(map[string]*busSessionSub),
		}
		bus.instances[row.InstanceID] = instSub

		// Forward instance events to the bus channel.
		go bus.forwardInstanceEvents(subCtx, row.InstanceID, events)
	}

	sub := &busSessionSub{
		projectID:       projectID,
		sessionID:       row.ID,
		nativeSessionID: row.NativeSessionID,
		instanceID:      row.InstanceID,
		backend:         agents.BackendID(row.Backend),
		detailMode:      detailMode,
		questionCalls:   make(map[string]struct{}),
	}
	instSub.sessions[row.ID] = sub
	bus.sessions[row.ID] = sub

	// 2. Compute Replay or Resync if requested.
	resyncNeeded := false
	if lastEventID > 0 {
		replay, covered := m.service.instances.ReplaySince(row.InstanceID, lastEventID)
		if !covered {
			resyncNeeded = true
			// Push a resync frame for this session on the bus.
			resyncData, _ := json.Marshal(map[string]string{"sessionId": row.ID})
			select {
			case bus.out <- busEnvelope{id: 0, eventType: "resync", data: resyncData}:
			default:
			}
			if m.eventsMgr != nil {
				m.eventsMgr.PushToBus(uuid, events.EventEnvelope{
					Channel:   events.ChannelSessions,
					TargetID:  row.ID,
					EventType: "resync",
					Timestamp: events.NowMillis(),
					Payload:   resyncData,
				})
			}
		} else {
			for _, ev := range replay {
				if !matchesSessionRow(sub, ev) {
					continue
				}
				var ok bool
				ev, ok = sub.filterForDelivery(ev)
				if !ok {
					continue
				}
				if ev.SessionID != "" {
					ev.SessionID = row.ID
				}
				if err := ev.Validate(); err != nil {
					continue
				}
				payload, err := json.Marshal(ev)
				if err != nil {
					continue
				}
				select {
				case bus.out <- busEnvelope{id: ev.Sequence, eventType: string(ev.Type), data: payload}:
				default:
				}
				if m.eventsMgr != nil {
					m.eventsMgr.PushToBus(uuid, events.EventEnvelope{
						ID:        ev.Sequence,
						Channel:   events.ChannelSessions,
						TargetID:  row.ID,
						EventType: string(ev.Type),
						Timestamp: events.NowMillis(),
						Payload:   payload,
					})
				}
			}
			// Everything at or below this sequence is now replayed for this
			// session; live forwarding must not deliver it again.
			if len(replay) > 0 {
				sub.replayWatermark = replay[len(replay)-1].Sequence
			}
		}
	}

	// 3. Build snapshot: turn state, interactions & projected activeTurn.
	ref := agents.SessionRef{
		InstanceID: row.InstanceID,
		Backend:    agents.BackendID(row.Backend),
		SessionID:  row.NativeSessionID,
		Title:      row.Title,
	}
	m.service.alignTurnState(ctx, agents.BackendID(row.Backend), ref)

	turnPhase := agents.TurnEnded
	turnOutcome := agents.TurnCompleted
	if m.service.turnTracker.Of(agents.BackendID(row.Backend), row.NativeSessionID) == TurnRunning {
		turnPhase = agents.TurnStarted
		turnOutcome = ""
	}
	turnPayload := &agents.TurnPayload{
		ID:      turnSnapshotID,
		Phase:   turnPhase,
		Outcome: turnOutcome,
	}

	interactions := m.getInteractionsSnapshot(ctx, ref)
	var activeTurn *TurnSnapshot
	if m.service.projection != nil {
		activeTurn = m.service.projection.Snapshot(row.ID)
	}

	return &SubscriptionSnapshot{
		SessionID:    row.ID,
		Turn:         turnPayload,
		Interactions: interactions,
		Resync:       resyncNeeded,
		ActiveTurn:   activeTurn,
	}, nil
}

const summaryToolOutputMaxBytes = 512

// filterForDelivery applies the subscription's detail filter while preserving
// settled thinking, all tool steps (with bounded result output in summary mode),
// and untruncated question-interaction payloads.
func (sub *busSessionSub) filterForDelivery(ev agents.NormalizedEvent) (agents.NormalizedEvent, bool) {
	if sub.detailMode == detailFull {
		return ev, true
	}
	switch ev.Type {
	case agents.EventThinking:
		if ev.Thinking == nil || !ev.Thinking.Final {
			return ev, false
		}
		return ev, true
	case agents.EventToolCall:
		if ev.ToolCall == nil {
			return ev, false
		}
		if agents.ClassifyTool(ev.ToolCall.Name) == agents.ActionQuestion && ev.ToolCall.CallID != "" {
			if sub.questionCalls == nil {
				sub.questionCalls = make(map[string]struct{})
			}
			if len(sub.questionCalls) >= 64 {
				sub.questionCalls = make(map[string]struct{})
			}
			sub.questionCalls[ev.ToolCall.CallID] = struct{}{}
		}
		return ev, true
	case agents.EventToolResult:
		if ev.ToolResult == nil {
			return ev, false
		}
		if _, isQuestion := sub.questionCalls[ev.ToolResult.CallID]; !isQuestion && len(ev.ToolResult.Output) > summaryToolOutputMaxBytes {
			trCopy := *ev.ToolResult
			trCopy.Output = truncatePreview(ev.ToolResult.Output, summaryToolOutputMaxBytes)
			ev.ToolResult = &trCopy
		}
		return ev, true
	default:
		return ev, true
	}
}

// matchesSessionRow reports whether an event matches a subscribed session.
func matchesSessionRow(sub *busSessionSub, ev agents.NormalizedEvent) bool {
	if isSessionStrictEvent(ev.Type) {
		return ev.SessionID == sub.nativeSessionID
	}
	return ev.SessionID == "" || ev.SessionID == sub.nativeSessionID
}

type deltaBufferKey struct {
	sessionID string
	role      string
}

type bufferedDelta struct {
	ev    agents.NormalizedEvent
	order int
}

// forwardInstanceEvents continuously forwards events for an instance to the bus out channel,
// filtering per-session detail levels and coalescing rapid non-final message deltas.
func (b *ClientBus) forwardInstanceEvents(ctx context.Context, instanceID string, normEvents <-chan agents.NormalizedEvent) {
	pending := make(map[deltaBufferKey]*bufferedDelta)
	orderSeq := 0
	var flushTimer *time.Timer
	var flushCh <-chan time.Time

	stopTimer := func() {
		if flushTimer != nil {
			if !flushTimer.Stop() {
				select {
				case <-flushTimer.C:
				default:
				}
			}
			flushCh = nil
		}
	}

	armTimer := func() {
		if flushCh != nil {
			return
		}
		if flushTimer == nil {
			flushTimer = time.NewTimer(deltaCoalesceDelay)
		} else {
			flushTimer.Reset(deltaCoalesceDelay)
		}
		flushCh = flushTimer.C
	}

	pushEvent := func(sessionID string, ev agents.NormalizedEvent) {
		if err := ev.Validate(); err != nil {
			return
		}
		payload, err := json.Marshal(ev)
		if err != nil {
			return
		}
		select {
		case b.out <- busEnvelope{id: ev.Sequence, eventType: string(ev.Type), data: payload}:
		default:
		}
		if b.mgr.eventsMgr != nil {
			b.mgr.eventsMgr.PushToBus(b.id, events.EventEnvelope{
				ID:        ev.Sequence,
				Channel:   events.ChannelSessions,
				TargetID:  sessionID,
				EventType: string(ev.Type),
				Timestamp: events.NowMillis(),
				Payload:   payload,
			})
		}
	}

	flushPending := func() {
		stopTimer()
		if len(pending) == 0 {
			return
		}
		items := make([]*bufferedDelta, 0, len(pending))
		for k, v := range pending {
			items = append(items, v)
			delete(pending, k)
		}
		// Preserve arrival order across different session/role streams.
		for i := 0; i < len(items); i++ {
			for j := i + 1; j < len(items); j++ {
				if items[j].order < items[i].order {
					items[i], items[j] = items[j], items[i]
				}
			}
		}
		for _, item := range items {
			pushEvent(item.ev.SessionID, item.ev)
		}
	}

	defer stopTimer()

	for {
		select {
		case <-ctx.Done():
			return
		case <-flushCh:
			flushPending()
		case ev, ok := <-normEvents:
			if !ok {
				flushPending()
				return
			}
			isCoalesceableDelta := ev.Type == agents.EventMessage &&
				ev.Message != nil &&
				!ev.Message.Final &&
				len(ev.Message.Images) == 0

			if !isCoalesceableDelta {
				flushPending()
			}

			b.mu.Lock()
			instSub, ok := b.instances[instanceID]
			if !ok {
				b.mu.Unlock()
				return
			}
			var immediate []agents.NormalizedEvent
			for _, sub := range instSub.sessions {
				if sub.replayWatermark > 0 && ev.Sequence > 0 && ev.Sequence <= sub.replayWatermark {
					// The re-subscribe replay already owns this range.
					continue
				}
				if !matchesSessionRow(sub, ev) {
					continue
				}
				var ok bool
				ev, ok = sub.filterForDelivery(ev)
				if !ok {
					continue
				}
				cloned := ev
				if cloned.SessionID != "" {
					cloned.SessionID = sub.sessionID
				}
				if isCoalesceableDelta {
					key := deltaBufferKey{sessionID: sub.sessionID, role: ev.Message.Role}
					if existing, exists := pending[key]; exists {
						msgCopy := *existing.ev.Message
						msgCopy.Text += cloned.Message.Text
						if cloned.Message.Model != nil {
							msgCopy.Model = cloned.Message.Model
						}
						existing.ev.Message = &msgCopy
						existing.ev.Sequence = cloned.Sequence
						if !cloned.Timestamp.IsZero() {
							existing.ev.Timestamp = cloned.Timestamp
						}
					} else {
						msgCopy := *cloned.Message
						cloned.Message = &msgCopy
						orderSeq++
						pending[key] = &bufferedDelta{ev: cloned, order: orderSeq}
					}
					armTimer()
				} else {
					immediate = append(immediate, cloned)
				}
			}
			b.mu.Unlock()

			for _, item := range immediate {
				pushEvent(item.SessionID, item)
			}
		}
	}
}

func (m *EventBusManager) getInteractionsSnapshot(ctx context.Context, ref agents.SessionRef) interactionSnapshot {
	snapshot := interactionSnapshot{
		Permissions: []PermissionRequest{},
		Forms:       []FormInfo{},
	}
	if !m.service.capabilities(ref.Backend).ToolConfirmation {
		return snapshot
	}
	replier, err := m.service.replierFor(ref.Backend, "tool confirmation")
	if err != nil {
		return snapshot
	}
	perms, err := replier.ListPermissions(ctx, ref)
	if err == nil && perms != nil {
		snapshot.Permissions = perms
	}
	forms, err := replier.ListForms(ctx, ref)
	if err == nil && forms != nil {
		snapshot.Forms = forms
	}
	return snapshot
}

// UnsubscribeSession detaches a session from the client bus.
func (m *EventBusManager) UnsubscribeSession(uuid string, sessionID string) error {
	m.mu.RLock()
	bus, ok := m.buses[uuid]
	m.mu.RUnlock()

	if !ok {
		return nil
	}

	bus.mu.Lock()
	defer bus.mu.Unlock()

	sub, ok := bus.sessions[sessionID]
	if !ok {
		return nil
	}
	delete(bus.sessions, sessionID)

	instSub, ok := bus.instances[sub.instanceID]
	if ok {
		delete(instSub.sessions, sessionID)
		if len(instSub.sessions) == 0 {
			if instSub.cancel != nil {
				instSub.cancel()
			}
			delete(bus.instances, sub.instanceID)
		}
	}

	return nil
}

// ListSubscriptions returns the IDs of sessions currently subscribed to the bus.
func (m *EventBusManager) ListSubscriptions(uuid string) ([]string, error) {
	m.mu.RLock()
	bus, ok := m.buses[uuid]
	m.mu.RUnlock()

	if !ok {
		return []string{}, nil
	}

	bus.mu.Lock()
	defer bus.mu.Unlock()

	res := make([]string, 0, len(bus.sessions))
	for sid := range bus.sessions {
		res = append(res, sid)
	}
	return res, nil
}

// StreamBus streams events for the client bus as Server-Sent Events.
func (m *EventBusManager) StreamBus(ctx context.Context, uuid string, w io.Writer, flush func()) error {
	bus := m.GetOrCreate(uuid)

	connCtx, connCancel := context.WithCancel(ctx)
	defer connCancel()

	connID, outCh := bus.onConnect(connCancel)
	defer bus.onDisconnect(connID)

	// Send initial ready frame
	if _, err := io.WriteString(w, "event: ready\ndata: {}\n\n"); err != nil {
		return err
	}
	if flush != nil {
		flush()
	}

	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()

	var slow atomic.Bool

	for {
		select {
		case <-connCtx.Done():
			return connCtx.Err()
		case <-heartbeat.C:
			if _, err := io.WriteString(w, ": keep-alive\n\n"); err != nil {
				return err
			}
			if flush != nil {
				flush()
			}
		case env, ok := <-outCh:
			if !ok {
				if slow.Load() {
					return errSlowClient
				}
				return nil
			}
			var err error
			if env.id > 0 {
				_, err = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", env.id, env.eventType, env.data)
			} else {
				_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", env.eventType, env.data)
			}
			if err != nil {
				return err
			}
			if flush != nil {
				flush()
			}
		}
	}
}

// RebindNativeSession points the subscriptions of one indexed session at the
// native id its backend assigned on the first turn.
func (m *EventBusManager) RebindNativeSession(sessionID, nativeSessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, bus := range m.buses {
		bus.mu.Lock()
		if sub, ok := bus.sessions[sessionID]; ok {
			sub.nativeSessionID = nativeSessionID
		}
		bus.mu.Unlock()
	}
}

// BroadcastTurnEnded notifies connected client buses that a session's turn has ended.
func (m *EventBusManager) BroadcastTurnEnded(nativeSessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ev := agents.NormalizedEvent{
		Type:      agents.EventTurn,
		Timestamp: time.Now().UTC(),
		Turn: &agents.TurnPayload{
			ID:      "reconciled-turn-end",
			Phase:   agents.TurnEnded,
			Outcome: agents.TurnCompleted,
		},
	}

	for _, bus := range m.buses {
		bus.mu.Lock()
		for _, sub := range bus.sessions {
			if sub.nativeSessionID == nativeSessionID {
				cloned := ev
				cloned.SessionID = sub.sessionID
				cloned.InstanceID = sub.instanceID
				cloned.Backend = sub.backend
				payload, err := json.Marshal(cloned)
				if err == nil {
					select {
					case bus.out <- busEnvelope{id: 0, eventType: string(cloned.Type), data: payload}:
					default:
					}
					if m.eventsMgr != nil {
						m.eventsMgr.Broadcast(events.EventEnvelope{
							Channel:   events.ChannelSessions,
							TargetID:  sub.sessionID,
							EventType: string(cloned.Type),
							Timestamp: events.NowMillis(),
							Payload:   payload,
						})
					}
				}
			}
		}
		bus.mu.Unlock()
	}
}
