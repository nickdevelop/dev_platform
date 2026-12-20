package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"devplatform/internal/app/events"
	"devplatform/internal/core/agents"
)

// TestEventBusMultiUUIDIsolation verifies that events for different sessions are isolated
// between different client bus UUIDs.
func TestEventBusMultiUUIDIsolation(t *testing.T) {
	env := newTestEnv(t)
	eventsMgr := events.NewManager()
	env.svc.SetEventsManager(eventsMgr)
	eventsMgr.RegisterHandler(events.ChannelSessions, env.svc)

	s1 := createNativeSession(t, env, "native-1")
	s2 := createNativeSession(t, env, "native-2")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	w1 := &recordingWriter{}
	w2 := &recordingWriter{}

	busID1 := "uuid-bus-1"
	busID2 := "uuid-bus-2"

	go func() {
		_ = eventsMgr.StreamBus(ctx, busID1, w1, nil, nil)
	}()
	go func() {
		_ = eventsMgr.StreamBus(ctx, busID2, w2, nil, nil)
	}()

	// Wait for both buses to send initial "ready" frame
	waitForFrames(t, w1, 1)
	waitForFrames(t, w2, 1)

	// Bus 1 subscribes to session 1
	res1, err := eventsMgr.Subscribe(ctx, busID1, events.SubscribeRequest{
		Channel:   events.ChannelSessions,
		TargetID:  s1.ID,
		ProjectID: env.projectID,
	})
	if err != nil {
		t.Fatalf("Subscribe s1 on bus 1: %v", err)
	}
	snap1, _ := res1.Snapshot.(*SubscriptionSnapshot)
	if snap1 == nil || snap1.SessionID != s1.ID {
		t.Fatalf("got snap1 session %+v, want %q", snap1, s1.ID)
	}

	// Bus 2 subscribes to session 2
	res2, err := eventsMgr.Subscribe(ctx, busID2, events.SubscribeRequest{
		Channel:   events.ChannelSessions,
		TargetID:  s2.ID,
		ProjectID: env.projectID,
	})
	if err != nil {
		t.Fatalf("Subscribe s2 on bus 2: %v", err)
	}
	snap2, _ := res2.Snapshot.(*SubscriptionSnapshot)
	if snap2 == nil || snap2.SessionID != s2.ID {
		t.Fatalf("got snap2 session %+v, want %q", snap2, s2.ID)
	}

	// Emit event for session 1
	env.fake.emit(t, env.instanceID, streamMessageEvent(1, "native-1", "hello session 1"))

	// Bus 1 should receive the event (ready frame + message = 2 frames)
	waitForFrames(t, w1, 2)
	frames1 := parseFrames(t, w1.Bytes())
	if len(frames1) != 2 {
		t.Fatalf("bus 1 got %d frames, want 2", len(frames1))
	}
	if frames1[1].event != "message" {
		t.Errorf("bus 1 frame 1 event = %q, want message", frames1[1].event)
	}

	// Bus 2 must NOT receive session 1's event (still only 1 frame)
	time.Sleep(50 * time.Millisecond)
	frames2 := parseFrames(t, w2.Bytes())
	if len(frames2) != 1 {
		t.Fatalf("bus 2 unexpectedly received session 1 event: %+v", frames2)
	}

	// Emit event for session 2
	env.fake.emit(t, env.instanceID, streamMessageEvent(2, "native-2", "hello session 2"))

	// Now Bus 2 should receive its event (ready frame + message = 2 frames)
	waitForFrames(t, w2, 2)
	frames2 = parseFrames(t, w2.Bytes())
	if len(frames2) != 2 {
		t.Fatalf("bus 2 got %d frames, want 2", len(frames2))
	}
	if frames2[1].event != "message" {
		t.Errorf("bus 2 frame 1 event = %q, want message", frames2[1].event)
	}
}

// TestEventBusUnsubscribe verifies that unsubscribed sessions stop receiving events on the bus
// and empty ClientBus entries are reclaimed.
func TestEventBusUnsubscribe(t *testing.T) {
	env := newTestEnv(t)
	eventsMgr := events.NewManager()
	env.svc.SetEventsManager(eventsMgr)
	eventsMgr.RegisterHandler(events.ChannelSessions, env.svc)

	s1 := createNativeSession(t, env, "native-unsub")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	w := &recordingWriter{}
	busID := "uuid-unsub-bus"

	go func() {
		_ = eventsMgr.StreamBus(ctx, busID, w, nil, nil)
	}()

	waitForFrames(t, w, 1) // ready frame

	if _, err := eventsMgr.Subscribe(ctx, busID, events.SubscribeRequest{
		Channel:   events.ChannelSessions,
		TargetID:  s1.ID,
		ProjectID: env.projectID,
	}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	// Verify subscription exists
	subs, err := env.svc.eventBus.ListSubscriptions(busID)
	if err != nil || len(subs) != 1 || subs[0] != s1.ID {
		t.Fatalf("ListSubscriptions got %v, want [%s]", subs, s1.ID)
	}

	// Unsubscribe via eventsMgr -> triggers OnUnsubscribe and reclaims empty sessions.ClientBus
	if err := eventsMgr.Unsubscribe(ctx, busID, events.ChannelSessions, s1.ID); err != nil {
		t.Fatalf("Unsubscribe: %v", err)
	}

	subs, err = env.svc.eventBus.ListSubscriptions(busID)
	if err != nil || len(subs) != 0 {
		t.Fatalf("ListSubscriptions after unsub got %v, want empty", subs)
	}
	env.svc.eventBus.mu.RLock()
	_, stillExists := env.svc.eventBus.buses[busID]
	env.svc.eventBus.mu.RUnlock()
	if stillExists {
		t.Fatalf("expected sessions ClientBus %q to be reclaimed after last unsubscribe", busID)
	}

	// Emit event for s1
	env.fake.emit(t, env.instanceID, streamMessageEvent(1, "native-unsub", "should not appear"))
	time.Sleep(50 * time.Millisecond)

	frames := parseFrames(t, w.Bytes())
	if len(frames) != 1 {
		t.Fatalf("got %d frames after unsubscribe, want 1", len(frames))
	}
}

// TestEventBusRemoveBusReclaimsSessionForwarder verifies that events.Manager.RemoveBus
// triggers ChannelHandler.OnUnsubscribe so session ClientBus and instance forwarders are reclaimed.
func TestEventBusRemoveBusReclaimsSessionForwarder(t *testing.T) {
	env := newTestEnv(t)
	eventsMgr := events.NewManager()
	env.svc.SetEventsManager(eventsMgr)
	eventsMgr.RegisterHandler(events.ChannelSessions, env.svc)

	s1 := createNativeSession(t, env, "native-gc-reclaim")
	busID := "uuid-gc-reclaim"

	if _, err := eventsMgr.Subscribe(context.Background(), busID, events.SubscribeRequest{
		Channel:   events.ChannelSessions,
		TargetID:  s1.ID,
		ProjectID: env.projectID,
	}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	eventsMgr.RemoveBus(busID)

	subs, err := env.svc.eventBus.ListSubscriptions(busID)
	if err != nil || len(subs) != 0 {
		t.Fatalf("expected empty sessions subscriptions after RemoveBus, got %v (err=%v)", subs, err)
	}
	env.svc.eventBus.mu.RLock()
	_, stillExists := env.svc.eventBus.buses[busID]
	env.svc.eventBus.mu.RUnlock()
	if stillExists {
		t.Fatalf("expected sessions ClientBus %q to be deleted after RemoveBus", busID)
	}
}

// TestEventBusHTTPHandlers verifies the REST endpoints for event bus.
func TestEventBusHTTPHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	env := newTestEnv(t)
	session := createNativeSession(t, env, "native-http")

	eventsMgr := events.NewManager()
	eventsService := events.NewService(eventsMgr)
	eventsMgr.RegisterHandler(events.ChannelSessions, env.svc)
	env.svc.SetEventsManager(eventsMgr)

	r := gin.New()
	api := r.Group("/api")
	env.svc.RegisterRoutes(api)
	eventsService.RegisterRoutes(api)

	busID := "test-http-bus-uuid"

	// 1. POST /api/events/bus/:uuid/subscriptions
	body, _ := json.Marshal(map[string]any{
		"channel":   events.ChannelSessions,
		"targetId":  session.ID,
		"projectId": env.projectID,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/events/bus/"+busID+"/subscriptions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/events/bus/:uuid/subscriptions returned %d: %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Channel  string                `json:"channel"`
		TargetID string                `json:"targetId"`
		Snapshot *SubscriptionSnapshot `json:"snapshot"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if resp.Snapshot == nil || resp.Snapshot.SessionID != session.ID {
		t.Errorf("snapshot SessionID = %+v, want %q", resp.Snapshot, session.ID)
	}
	if resp.Snapshot.Turn == nil || resp.Snapshot.Turn.Phase != agents.TurnEnded {
		t.Errorf("snapshot Turn = %+v, want Phase=ended", resp.Snapshot.Turn)
	}

	// 2. GET /api/events/bus/:uuid/subscriptions
	reqList := httptest.NewRequest(http.MethodGet, "/api/events/bus/"+busID+"/subscriptions", nil)
	recList := httptest.NewRecorder()
	r.ServeHTTP(recList, reqList)

	if recList.Code != http.StatusOK {
		t.Fatalf("GET /api/events/bus/:uuid/subscriptions returned %d: %s", recList.Code, recList.Body.String())
	}
	var listResp struct {
		Subscriptions map[string][]string `json:"subscriptions"`
	}
	if err := json.Unmarshal(recList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	sessSubs := listResp.Subscriptions["sessions"]
	if len(sessSubs) != 1 || sessSubs[0] != session.ID {
		t.Errorf("list subscriptions = %v, want [%s]", sessSubs, session.ID)
	}

	// 3. DELETE /api/events/bus/:uuid/subscriptions/:channel/:targetId
	reqDel := httptest.NewRequest(http.MethodDelete, "/api/events/bus/"+busID+"/subscriptions/sessions/"+session.ID, nil)
	recDel := httptest.NewRecorder()
	r.ServeHTTP(recDel, reqDel)

	if recDel.Code != http.StatusOK {
		t.Fatalf("DELETE returned %d: %s", recDel.Code, recDel.Body.String())
	}

	// 4. Verify list is now empty
	recListAfter := httptest.NewRecorder()
	r.ServeHTTP(recListAfter, reqList)
	var listRespAfter struct {
		Subscriptions map[string][]string `json:"subscriptions"`
	}
	_ = json.Unmarshal(recListAfter.Body.Bytes(), &listRespAfter)
	if len(listRespAfter.Subscriptions["sessions"]) != 0 {
		t.Errorf("after delete, subscriptions = %v, want []", listRespAfter.Subscriptions["sessions"])
	}
}

// TestEventBusConnectionDisplacement verifies that when a new SSE connection attaches
// to the same bus UUID, the previous connection is displaced/terminated, and all subsequent
// session events are delivered exclusively to the new connection without splitting or missing.
func TestEventBusConnectionDisplacement(t *testing.T) {
	env := newTestEnv(t)
	eventsMgr := events.NewManager()
	env.svc.SetEventsManager(eventsMgr)
	eventsMgr.RegisterHandler(events.ChannelSessions, env.svc)

	s := createNativeSession(t, env, "native-displace")

	busID := "uuid-displace-bus"

	// 1. Conn 1 starts
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()

	w1 := &recordingWriter{}
	done1 := make(chan error, 1)
	go func() {
		done1 <- eventsMgr.StreamBus(ctx1, busID, w1, nil, nil)
	}()

	waitForFrames(t, w1, 1) // ready frame

	// Subscribe to session s
	_, err := eventsMgr.Subscribe(ctx1, busID, events.SubscribeRequest{
		Channel:   events.ChannelSessions,
		TargetID:  s.ID,
		ProjectID: env.projectID,
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	// 2. Conn 2 connects to the same busID
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()

	w2 := &recordingWriter{}
	done2 := make(chan error, 1)
	go func() {
		done2 <- eventsMgr.StreamBus(ctx2, busID, w2, nil, nil)
	}()

	// Conn 1 should be displaced and exit promptly
	select {
	case <-done1:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("conn 1 was not displaced promptly")
	}

	waitForFrames(t, w2, 1) // ready frame on conn 2

	// Emit 5 sequential message events
	for i := 1; i <= 5; i++ {
		env.fake.emit(t, env.instanceID, streamMessageEvent(uint64(i), "native-displace", fmt.Sprintf("msg-%d", i)))
	}

	// Wait for 5 messages on conn 2 (ready + 5 = 6 frames)
	waitForFrames(t, w2, 6)

	// Conn 1 must NOT have received any of the 5 messages
	frames1 := parseFrames(t, w1.Bytes())
	if len(frames1) != 1 {
		t.Fatalf("conn 1 received unexpected frames: %+v", frames1)
	}

	// Conn 2 must have received all 5 messages sequentially
	frames2 := parseFrames(t, w2.Bytes())
	if len(frames2) != 6 {
		t.Fatalf("conn 2 got %d frames, want 6", len(frames2))
	}
	for i := 1; i <= 5; i++ {
		expectedID := strconv.Itoa(i)
		if frames2[i].id != expectedID {
			t.Errorf("frame %d id = %s, want %s", i, frames2[i].id, expectedID)
		}
	}
}

// TestEventBusFilterDoesNotLeakAcrossSubscribers verifies that a summary-mode
// subscriber filtering a shared (non-session-strict) event does not mutate the
// event seen by a full-mode subscriber attached to the same instance.
func TestEventBusFilterDoesNotLeakAcrossSubscribers(t *testing.T) {
	env := newTestEnv(t)
	eventsMgr := events.NewManager()
	env.svc.SetEventsManager(eventsMgr)

	sSummary := createNativeSession(t, env, "native-summary")
	sFull := createNativeSession(t, env, "native-full")

	busID := "uuid-multi-detail-bus"
	bus := env.svc.eventBus.GetOrCreate(busID)

	longOut := string(bytes.Repeat([]byte("a"), summaryToolOutputMaxBytes+200))
	instSub := &busInstanceSub{
		instanceID: env.instanceID,
		sessions: map[string]*busSessionSub{
			sSummary.ID: {
				projectID:       env.projectID,
				sessionID:       sSummary.ID,
				nativeSessionID: "native-summary",
				instanceID:      env.instanceID,
				detailMode:      detailSummary,
				questionCalls:   map[string]struct{}{},
			},
			sFull.ID: {
				projectID:       env.projectID,
				sessionID:       sFull.ID,
				nativeSessionID: "native-full",
				instanceID:      env.instanceID,
				detailMode:      detailFull,
				questionCalls:   map[string]struct{}{},
			},
		},
	}

	// Simulate the forwarding loop across both subscribers using a shared
	// non-session-strict event (empty SessionID). Run multiple iterations to
	// defeat randomized map order.
	for i := 0; i < 20; i++ {
		sharedEv := agents.NormalizedEvent{
			Type:       agents.EventToolResult,
			InstanceID: env.instanceID,
			Sequence:   uint64(i + 1),
			Timestamp:  time.Now().UTC(),
			ToolResult: &agents.ToolResultPayload{
				CallID: "call-1",
				Output: longOut,
			},
		}
		for _, sub := range instSub.sessions {
			filteredEv, ok := sub.filterForDelivery(sharedEv)
			if !ok {
				t.Fatalf("unexpected drop for %s", sub.sessionID)
			}
			if sub.detailMode == detailFull && len(filteredEv.ToolResult.Output) != len(longOut) {
				t.Fatalf("full subscriber received truncated output: len=%d, want=%d", len(filteredEv.ToolResult.Output), len(longOut))
			}
			if sub.detailMode == detailSummary && len(filteredEv.ToolResult.Output) >= len(longOut) {
				t.Fatalf("summary subscriber did not truncate output: len=%d", len(filteredEv.ToolResult.Output))
			}
		}
	}
	_ = bus
}

// TestEventBusForwarderRemovesInstanceOnChannelClose verifies that when the
// upstream normalized event channel closes, forwardInstanceEvents removes the
// dead busInstanceSub entry so subsequent subscriptions start a fresh forwarder.
func TestEventBusForwarderRemovesInstanceOnChannelClose(t *testing.T) {
	env := newTestEnv(t)
	bus := env.svc.eventBus.GetOrCreate("uuid-close-cleanup")
	ch := make(chan agents.NormalizedEvent)
	instSub := &busInstanceSub{
		instanceID: "inst-close",
		sessions:   map[string]*busSessionSub{},
	}
	bus.mu.Lock()
	bus.instances["inst-close"] = instSub
	bus.mu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		bus.forwardInstanceEvents(context.Background(), "inst-close", instSub, ch)
	}()

	close(ch)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("forwardInstanceEvents did not exit after channel close")
	}

	bus.mu.Lock()
	_, exists := bus.instances["inst-close"]
	bus.mu.Unlock()
	if exists {
		t.Fatal("expected dead busInstanceSub entry to be removed after channel close")
	}
}
