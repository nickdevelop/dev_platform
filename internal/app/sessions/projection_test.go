package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"devplatform/internal/app/events"
	"devplatform/internal/core/agents"
)

func TestTurnProjectionProgressInFlightAndChanges(t *testing.T) {
	env := newTestEnv(t)

	eventsMgr := events.NewManager()
	env.svc.SetEventsManager(eventsMgr)
	eventsMgr.RegisterHandler(events.ChannelSessions, env.svc)

	callCount := 0
	env.svc.workspaceChanges = func(_ context.Context, projectID, worktreeID uint) (WorkspaceChangeSummary, error) {
		callCount++
		if callCount == 1 {
			// Baseline at turn start: pre-existing dirty file stays untouched.
			return WorkspaceChangeSummary{
				IsGit: true,
				Files: []WorkspaceFileChange{
					{Path: "preexisting.txt", Status: "modified", Additions: 1, Deletions: 0, Signature: "sig-old"},
				},
			}, nil
		}
		return WorkspaceChangeSummary{
			IsGit: true,
			Files: []WorkspaceFileChange{
				{Path: "preexisting.txt", Status: "modified", Additions: 1, Deletions: 0, Signature: "sig-old"},
				{Path: "src/app.go", Status: "modified", Additions: 10, Deletions: 2, Signature: "sig-new"},
			},
		}, nil
	}

	sess := createNativeSession(t, env, "native-proj-1")
	busID := "bus-proj-1"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	w := &recordingWriter{}
	go func() {
		_ = eventsMgr.StreamBus(ctx, busID, w, nil, nil)
	}()
	waitForFrames(t, w, 1)

	if _, err := eventsMgr.Subscribe(ctx, busID, events.SubscribeRequest{
		Channel:   events.ChannelSessions,
		TargetID:  sess.ID,
		ProjectID: env.projectID,
	}); err != nil {
		t.Fatalf("Subscribe failed: %v", err)
	}

	// Emit a turn sequence: TurnStarted -> Thinking -> ToolCall(read) -> ToolResult -> ToolCall(edit) -> Message chunks -> TurnEnded.
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:      agents.EventTurn,
		SessionID: "native-proj-1",
		Sequence:  1,
		Timestamp: time.Now().UTC(),
		Turn:      &agents.TurnPayload{ID: "t-1", Phase: agents.TurnStarted},
	})
	// Unsettled thinking delta should be dropped from summary SSE bus, while settled
	// thinking, tool steps, turn_progress, and turn_changes all arrive.
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:      agents.EventThinking,
		SessionID: "native-proj-1",
		Sequence:  1,
		Timestamp: time.Now().UTC(),
		Thinking:  &agents.ThinkingPayload{Text: "streaming delta", Final: false},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:      agents.EventThinking,
		SessionID: "native-proj-1",
		Sequence:  2,
		Timestamp: time.Now().UTC(),
		Thinking:  &agents.ThinkingPayload{Text: "analyzing code", Final: true, DurationMs: 1200},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:      agents.EventToolCall,
		SessionID: "native-proj-1",
		Sequence:  3,
		Timestamp: time.Now().UTC(),
		ToolCall:  &agents.ToolCallPayload{CallID: "c-read", Name: "read", Input: json.RawMessage(`{"filePath":"src/app.go"}`)},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:       agents.EventToolResult,
		SessionID:  "native-proj-1",
		Sequence:   4,
		Timestamp:  time.Now().UTC(),
		ToolResult: &agents.ToolResultPayload{CallID: "c-read", Output: "package main"},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:      agents.EventToolCall,
		SessionID: "native-proj-1",
		Sequence:  5,
		Timestamp: time.Now().UTC(),
		ToolCall:  &agents.ToolCallPayload{CallID: "c-edit", Name: "edit", Input: json.RawMessage(`{"filePath":"src/app.go"}`)},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:       agents.EventToolResult,
		SessionID:  "native-proj-1",
		Sequence:   6,
		Timestamp:  time.Now().UTC(),
		ToolResult: &agents.ToolResultPayload{CallID: "c-edit", Output: "ok"},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:      agents.EventMessage,
		SessionID: "native-proj-1",
		Sequence:  7,
		Timestamp: time.Now().UTC(),
		Message:   &agents.MessagePayload{Role: "assistant", Text: "Part 1 ", Final: false},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:      agents.EventMessage,
		SessionID: "native-proj-1",
		Sequence:  8,
		Timestamp: time.Now().UTC(),
		Message:   &agents.MessagePayload{Role: "assistant", Text: "Part 2", Final: false},
	})

	// Wait briefly for coalesced message & projection to process.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snap := env.svc.projection.Snapshot(sess.ID)
		if snap != nil && snap.InFlightMessage != nil && snap.InFlightMessage.Text == "Part 1 Part 2" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Verify SubscriptionSnapshot exposes ActiveTurn in-flight buffer + progress.
	snap2, err := env.svc.eventBus.SubscribeSession(ctx, "bus-proj-2", env.projectID, sess.ID, 0)
	if err != nil {
		t.Fatalf("second subscribe failed: %v", err)
	}
	if snap2.ActiveTurn == nil || snap2.ActiveTurn.InFlightMessage == nil {
		t.Fatalf("expected ActiveTurn.InFlightMessage in snapshot, got %+v", snap2.ActiveTurn)
	}
	if snap2.ActiveTurn.InFlightMessage.Text != "Part 1 Part 2" {
		t.Errorf("InFlightMessage.Text = %q, want %q", snap2.ActiveTurn.InFlightMessage.Text, "Part 1 Part 2")
	}

	// Finish turn.
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:      agents.EventMessage,
		SessionID: "native-proj-1",
		Sequence:  9,
		Timestamp: time.Now().UTC(),
		Message:   &agents.MessagePayload{Role: "assistant", Text: "Part 1 Part 2", Final: true},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:      agents.EventTurn,
		SessionID: "native-proj-1",
		Sequence:  10,
		Timestamp: time.Now().UTC(),
		Turn:      &agents.TurnPayload{ID: "t-1", Phase: agents.TurnEnded, Outcome: agents.TurnCompleted},
	})

	deadline = time.Now().Add(2 * time.Second)
	var activity TurnActivityResponse
	for time.Now().Before(deadline) {
		act, ok := env.svc.projection.Activity(sess.ID, "t-1")
		if ok && act.Phase == agents.TurnEnded && act.Changes != nil && len(act.Changes.Files) == 1 {
			activity = *act
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if activity.TurnID != "t-1" || len(activity.Steps) != 3 {
		t.Fatalf("expected 3 steps (thinking + read + edit), got %+v", activity)
	}
	if activity.Changes == nil || len(activity.Changes.Files) != 1 || activity.Changes.Files[0].Path != "src/app.go" {
		t.Fatalf("expected only src/app.go in turn changes (excluding untouched preexisting.txt), got %+v", activity.Changes)
	}

	// Summary SSE bus should filter non-final thinking deltas, while delivering
	// settled thinking, tool_call, tool_result, turn_progress, and turn_changes.
	time.Sleep(60 * time.Millisecond)
	frames := parseFrames(t, w.Bytes())
	hasSettledThinking := false
	hasToolCall := false
	hasToolResult := false
	hasProgress := false
	hasChanges := false
	for _, f := range frames {
		if f.event == "thinking" {
			if strings.Contains(f.data, `"streaming delta"`) {
				t.Fatalf("summary bus unexpectedly received non-final thinking delta: %s", f.data)
			}
			if strings.Contains(f.data, `"analyzing code"`) {
				hasSettledThinking = true
			}
		}
		if f.event == "tool_call" {
			hasToolCall = true
		}
		if f.event == "tool_result" {
			hasToolResult = true
		}
		if f.event == "turn_progress" {
			hasProgress = true
		}
		if f.event == "turn_changes" {
			hasChanges = true
		}
	}
	if !hasSettledThinking || !hasToolCall || !hasToolResult || !hasProgress || !hasChanges {
		t.Errorf("expected settled thinking (%v), tool_call (%v), tool_result (%v), turn_progress (%v), turn_changes (%v)",
			hasSettledThinking, hasToolCall, hasToolResult, hasProgress, hasChanges)
	}

	// Verify HTTP GET /projects/:id/sessions/:sessionId/turns/activity
	gin.SetMode(gin.TestMode)
	r := gin.New()
	env.svc.RegisterRoutes(r)
	rec := httptest.NewRecorder()
	url := "/projects/" + strconv.FormatUint(uint64(env.projectID), 10) + "/sessions/" + sess.ID + "/turns/activity?turnId=t-1"
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET turns/activity = %d: %s", rec.Code, rec.Body.String())
	}
	var gotResp TurnActivityResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &gotResp); err != nil {
		t.Fatalf("unmarshal activity: %v", err)
	}
	if gotResp.Source != "live" || len(gotResp.Steps) != 3 {
		t.Errorf("unexpected HTTP activity response: %+v", gotResp)
	}
}

func TestSummaryStreamKeepsQuestionToolCalls(t *testing.T) {
	env := newTestEnv(t)
	eventsMgr := events.NewManager()
	env.svc.SetEventsManager(eventsMgr)
	eventsMgr.RegisterHandler(events.ChannelSessions, env.svc)

	sess := createNativeSession(t, env, "native-q-1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	w := &recordingWriter{}
	busID := "bus-q-1"
	go func() {
		_ = eventsMgr.StreamBus(ctx, busID, w, nil, nil)
	}()
	waitForFrames(t, w, 1)

	if _, err := eventsMgr.Subscribe(ctx, busID, events.SubscribeRequest{
		Channel:   events.ChannelSessions,
		TargetID:  sess.ID,
		ProjectID: env.projectID,
	}); err != nil {
		t.Fatalf("Subscribe failed: %v", err)
	}

	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:      agents.EventToolCall,
		SessionID: "native-q-1",
		Sequence:  1,
		Timestamp: time.Now().UTC(),
		ToolCall:  &agents.ToolCallPayload{CallID: "q-1", Name: "question", Input: json.RawMessage(`{"question":"Proceed?"}`)},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:       agents.EventToolResult,
		SessionID:  "native-q-1",
		Sequence:   2,
		Timestamp:  time.Now().UTC(),
		ToolResult: &agents.ToolResultPayload{CallID: "q-1", Output: "Yes"},
	})

	// Expect ready + turn_progress + question tool_call + tool_result frames.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		frames := parseFrames(t, w.Bytes())
		hasCall, hasResult := false, false
		for _, f := range frames {
			switch f.event {
			case "tool_call":
				hasCall = true
			case "tool_result":
				hasResult = true
			}
		}
		if hasCall && hasResult {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected question tool_call and tool_result in summary stream, got %+v", parseFrames(t, w.Bytes()))
}

func TestTurnProjectionEmptyChangesSerializeAsArray(t *testing.T) {
	env := newTestEnv(t)
	env.svc.workspaceChanges = func(context.Context, uint, uint) (WorkspaceChangeSummary, error) {
		return WorkspaceChangeSummary{IsGit: true, Files: nil}, nil
	}
	sess := createNativeSession(t, env, "native-empty-chg")

	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:      agents.EventTurn,
		SessionID: "native-empty-chg",
		Sequence:  1,
		Timestamp: time.Now().UTC(),
		Turn:      &agents.TurnPayload{ID: "t-empty", Phase: agents.TurnStarted},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		Type:      agents.EventTurn,
		SessionID: "native-empty-chg",
		Sequence:  2,
		Timestamp: time.Now().UTC(),
		Turn:      &agents.TurnPayload{ID: "t-empty", Phase: agents.TurnEnded, Outcome: agents.TurnCompleted},
	})

	deadline := time.Now().Add(2 * time.Second)
	var snap *TurnSnapshot
	for time.Now().Before(deadline) {
		s := env.svc.projection.Snapshot(sess.ID)
		if s != nil && s.Phase == agents.TurnEnded && s.Changes != nil {
			snap = s
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if snap == nil || snap.Changes == nil {
		t.Fatalf("expected settled snapshot with non-nil Changes, got %+v", snap)
	}
	if snap.Changes.Files == nil {
		t.Fatalf("expected snap.Changes.Files to be empty non-nil slice, got nil")
	}
	rawSnap, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	if strings.Contains(string(rawSnap), `"files":null`) {
		t.Fatalf("snapshot JSON must not serialize files as null: %s", string(rawSnap))
	}

	act, ok := env.svc.projection.Activity(sess.ID, "t-empty")
	if !ok || act.Changes == nil || act.Changes.Files == nil {
		t.Fatalf("expected activity Changes.Files to be non-nil slice, got %+v", act)
	}
	rawAct, err := json.Marshal(act)
	if err != nil {
		t.Fatalf("marshal activity: %v", err)
	}
	if strings.Contains(string(rawAct), `"files":null`) {
		t.Fatalf("activity JSON must not serialize files as null: %s", string(rawAct))
	}
}

func TestTurnProjectionCloseAndReEnsurePreservesNewWatcher(t *testing.T) {
	env := newTestEnv(t)
	sess := createNativeSession(t, env, "native-proj-close")

	env.svc.projection.Ensure(sess.InstanceID)
	env.svc.projection.Close()
	env.svc.projection.Ensure(sess.InstanceID)

	time.Sleep(50 * time.Millisecond)

	env.svc.projection.mu.Lock()
	_, watching := env.svc.projection.watching[sess.InstanceID]
	env.svc.projection.mu.Unlock()
	if !watching {
		t.Fatal("expected re-ensured watcher to remain registered after prior goroutine exited")
	}
}

func TestDeleteIndexByNativeCleansProjectionAndHistoryRecorder(t *testing.T) {
	env := newTestEnv(t)
	sess := createNativeSession(t, env, "native-purge-1")

	env.svc.projection.RegisterSession(sessionMeta{
		sessionID:       sess.ID,
		projectID:       env.projectID,
		instanceID:      sess.InstanceID,
		backend:         sess.Backend,
		nativeSessionID: sess.NativeSessionID,
	})
	env.svc.historyRecorder.getOrCreate(sessionMeta{
		sessionID:       sess.ID,
		projectID:       env.projectID,
		backend:         sess.Backend,
		instanceID:      sess.InstanceID,
		nativeSessionID: sess.NativeSessionID,
	})

	if err := env.svc.DeleteIndexByNative(sess.Backend, []string{sess.NativeSessionID}); err != nil {
		t.Fatalf("DeleteIndexByNative: %v", err)
	}

	env.svc.projection.mu.Lock()
	_, projExists := env.svc.projection.sessions[sess.ID]
	env.svc.projection.mu.Unlock()
	if projExists {
		t.Fatal("expected projection state to be removed by DeleteIndexByNative")
	}

	env.svc.historyRecorder.mu.Lock()
	_, recExists := env.svc.historyRecorder.sessions[sess.ID]
	env.svc.historyRecorder.mu.Unlock()
	if recExists {
		t.Fatal("expected historyRecorder state to be removed by DeleteIndexByNative")
	}
}
