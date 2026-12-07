package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"devplatform/internal/core/agents"
)

func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for persisted history condition")
}

func TestHistoryRecorderPersistsSendAndStreamingTurnsOffline(t *testing.T) {
	env := newTestEnv(t)
	session := createNativeSession(t, env, "native-live-persist")

	if _, err := env.svc.Send(context.Background(), env.projectID, session.ID, "请检查测试", ""); err != nil {
		t.Fatalf("Send: %v", err)
	}

	ts := time.Now().UTC()
	// Emit streaming thinking + tool_call + tool_result + streaming assistant chunks + Final + TurnEnded.
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		InstanceID: env.instanceID,
		SessionID:  "native-live-persist",
		Backend:    agents.BackendPi,
		Timestamp:  ts,
		Type:       agents.EventTurn,
		Turn:       &agents.TurnPayload{ID: "turn-1", Phase: agents.TurnStarted},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		InstanceID: env.instanceID,
		SessionID:  "native-live-persist",
		Backend:    agents.BackendPi,
		Timestamp:  ts.Add(time.Millisecond),
		Type:       agents.EventThinking,
		Thinking:   &agents.ThinkingPayload{Text: "先看看", Final: false},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		InstanceID: env.instanceID,
		SessionID:  "native-live-persist",
		Backend:    agents.BackendPi,
		Timestamp:  ts.Add(2 * time.Millisecond),
		Type:       agents.EventThinking,
		Thinking:   &agents.ThinkingPayload{Text: "先看看文件", Final: true, DurationMs: 20},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		InstanceID: env.instanceID,
		SessionID:  "native-live-persist",
		Backend:    agents.BackendPi,
		Timestamp:  ts.Add(3 * time.Millisecond),
		Type:       agents.EventToolCall,
		ToolCall:   &agents.ToolCallPayload{CallID: "call-1", Name: "read_file", Input: json.RawMessage(`{"path":"go.mod"}`)},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		InstanceID: env.instanceID,
		SessionID:  "native-live-persist",
		Backend:    agents.BackendPi,
		Timestamp:  ts.Add(4 * time.Millisecond),
		Type:       agents.EventToolResult,
		ToolResult: &agents.ToolResultPayload{CallID: "call-1", Output: "module devplatform", IsError: false},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		InstanceID: env.instanceID,
		SessionID:  "native-live-persist",
		Backend:    agents.BackendPi,
		Timestamp:  ts.Add(5 * time.Millisecond),
		Type:       agents.EventMessage,
		Message:    &agents.MessagePayload{Role: "assistant", Text: "已经", Final: false},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		InstanceID: env.instanceID,
		SessionID:  "native-live-persist",
		Backend:    agents.BackendPi,
		Timestamp:  ts.Add(6 * time.Millisecond),
		Type:       agents.EventMessage,
		Message:    &agents.MessagePayload{Role: "assistant", Text: "已经检查完毕。", Final: true},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		InstanceID: env.instanceID,
		SessionID:  "native-live-persist",
		Backend:    agents.BackendPi,
		Timestamp:  ts.Add(7 * time.Millisecond),
		Type:       agents.EventTurn,
		Turn:       &agents.TurnPayload{ID: "turn-1", Phase: agents.TurnEnded, Outcome: agents.TurnCompleted},
	})

	waitForCondition(t, 2*time.Second, func() bool {
		cnt, _ := env.svc.historyStore.CountMessages(session.ID)
		return cnt == 5
	})

	// Simulate broken/offline agent backend; DB history must still serve completely.
	env.fake.mu.Lock()
	env.fake.historyErr = errors.New("agent binary corrupted")
	env.fake.caps = agents.Capabilities{}
	env.fake.mu.Unlock()

	hist, err := env.svc.History(context.Background(), env.projectID, session.ID)
	if err != nil {
		t.Fatalf("History offline: %v", err)
	}
	if len(hist.Events) != 5 {
		t.Fatalf("History events = %d, want 5: %+v", len(hist.Events), hist.Events)
	}
	if hist.Events[0].Message.Role != "user" || hist.Events[0].Message.Text != "请检查测试" {
		t.Errorf("events[0] = %+v, want user prompt", hist.Events[0].Message)
	}
	if hist.Events[1].Type != agents.EventThinking || hist.Events[1].Thinking.Text != "先看看文件" {
		t.Errorf("events[1] = %+v, want settled thinking", hist.Events[1])
	}
	if hist.Events[2].Type != agents.EventToolCall || hist.Events[2].ToolCall.Name != "read_file" {
		t.Errorf("events[2] = %+v, want tool_call", hist.Events[2])
	}
	if hist.Events[3].Type != agents.EventToolResult || hist.Events[3].ToolResult.Output != "module devplatform" {
		t.Errorf("events[3] = %+v, want tool_result", hist.Events[3])
	}
	if hist.Events[4].Message.Role != "assistant" || hist.Events[4].Message.Text != "已经检查完毕。" {
		t.Errorf("events[4] = %+v, want assistant message", hist.Events[4].Message)
	}

	env.fake.mu.Lock()
	defer env.fake.mu.Unlock()
	if len(env.fake.historyReqs) != 0 {
		t.Errorf("adapter.ListHistory called %d times, want 0", len(env.fake.historyReqs))
	}
}

func TestHistoryRecorderDeduplicatesStreamUserEchoAndDropsFailedSend(t *testing.T) {
	env := newTestEnv(t)
	session := createNativeSession(t, env, "native-echo")

	// Failed Send must not leave an orphaned user prompt in DB.
	env.fake.mu.Lock()
	env.fake.sendErr = errors.New("send failed")
	env.fake.mu.Unlock()
	if _, err := env.svc.Send(context.Background(), env.projectID, session.ID, "失败消息", ""); err == nil {
		t.Fatal("expected Send error")
	}
	if cnt, _ := env.svc.historyStore.CountMessages(session.ID); cnt != 0 {
		t.Fatalf("CountMessages after failed Send = %d, want 0", cnt)
	}

	env.fake.mu.Lock()
	env.fake.sendErr = nil
	env.fake.mu.Unlock()
	if _, err := env.svc.Send(context.Background(), env.projectID, session.ID, "成功消息", ""); err != nil {
		t.Fatalf("Send: %v", err)
	}

	// Simulate a backend (like opencode/pi) echoing the user prompt on the live stream.
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		InstanceID: env.instanceID,
		SessionID:  "native-echo",
		Backend:    agents.BackendPi,
		Timestamp:  time.Now().UTC(),
		Type:       agents.EventMessage,
		Message:    &agents.MessagePayload{Role: "user", Text: "成功消息", Final: true},
	})
	env.fake.emit(t, env.instanceID, agents.NormalizedEvent{
		InstanceID: env.instanceID,
		SessionID:  "native-echo",
		Backend:    agents.BackendPi,
		Timestamp:  time.Now().UTC().Add(time.Millisecond),
		Type:       agents.EventMessage,
		Message:    &agents.MessagePayload{Role: "assistant", Text: "收到", Final: true},
	})

	waitForCondition(t, 2*time.Second, func() bool {
		cnt, _ := env.svc.historyStore.CountMessages(session.ID)
		return cnt == 2
	})
	time.Sleep(30 * time.Millisecond)

	hist, err := env.svc.History(context.Background(), env.projectID, session.ID)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(hist.Events) != 2 {
		t.Fatalf("got %d events, want exactly 2 (no duplicate user echo)", len(hist.Events))
	}
}

func TestHistoryRecorderSavesAndServesImagesOffline(t *testing.T) {
	env := newTestEnv(t)
	env.svc.dataDir = t.TempDir()
	session := createNativeSession(t, env, "native-img-offline")

	img := agents.ImageAttachment{
		ID:        "upload-1",
		Name:      "shot.png",
		MediaType: "image/png",
		Data:      "cG5nLWRhdGE=", // "png-data"
	}
	if _, err := env.svc.Send(context.Background(), env.projectID, session.ID, "看这张图", "", []agents.ImageAttachment{img}); err != nil {
		t.Fatalf("Send with image: %v", err)
	}

	// Break adapter image reader + history reader.
	env.fake.mu.Lock()
	env.fake.historyImageErr = errors.New("backend dead")
	env.fake.historyErr = errors.New("backend dead")
	env.fake.mu.Unlock()

	lazyPage, err := env.svc.HistoryPage(context.Background(), env.projectID, session.ID, HistoryOptions{
		Limit:         20,
		IncludeImages: false,
	})
	if err != nil {
		t.Fatalf("HistoryPage lazy: %v", err)
	}
	if len(lazyPage.Events) != 1 || len(lazyPage.Events[0].Message.Images) != 1 {
		t.Fatalf("unexpected lazyPage: %+v", lazyPage)
	}
	gotLazy := lazyPage.Events[0].Message.Images[0]
	if gotLazy.Data != "" || gotLazy.URL == "" {
		t.Errorf("lazy image = %+v, want empty Data and lazy URL", gotLazy)
	}

	loadedImg, err := env.svc.HistoryImage(context.Background(), env.projectID, session.ID, "upload-1")
	if err != nil {
		t.Fatalf("HistoryImage offline: %v", err)
	}
	if loadedImg.Data != "cG5nLWRhdGE=" || loadedImg.MediaType != "image/png" {
		t.Errorf("HistoryImage = %+v, want persisted image data", loadedImg)
	}

	inlinePage, err := env.svc.History(context.Background(), env.projectID, session.ID)
	if err != nil {
		t.Fatalf("History inline: %v", err)
	}
	if inlinePage.Events[0].Message.Images[0].Data != "cG5nLWRhdGE=" {
		t.Errorf("inline Data = %q, want cG5nLWRhdGE=", inlinePage.Events[0].Message.Images[0].Data)
	}
}

func TestReloadHistoryIncrementalAppendAndDivergentReplace(t *testing.T) {
	env := newTestEnv(t)
	session := createNativeSession(t, env, "native-reload")
	t0 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Minute)

	// Seed DB via one-time init.
	env.fake.mu.Lock()
	env.fake.historyResult = agents.HistoryResult{
		Events: []agents.NormalizedEvent{
			{Type: agents.EventMessage, Timestamp: t0, Replayed: true, Message: &agents.MessagePayload{Role: "user", Text: "q1", Final: true}},
			{Type: agents.EventMessage, Timestamp: t1, Replayed: true, Message: &agents.MessagePayload{Role: "assistant", Text: "a1", Final: true}},
		},
	}
	env.fake.mu.Unlock()

	if _, err := env.svc.History(context.Background(), env.projectID, session.ID); err != nil {
		t.Fatalf("initial History: %v", err)
	}

	// 1. Agent appends a new turn in external CLI -> ReloadHistory appends while preserving t0/t1 timestamps on prefix.
	tLater := t0.Add(2 * time.Hour)
	env.fake.mu.Lock()
	env.fake.historyResult = agents.HistoryResult{
		Events: []agents.NormalizedEvent{
			{Type: agents.EventMessage, Timestamp: tLater, Replayed: true, Message: &agents.MessagePayload{Role: "user", Text: "q1", Final: true}},
			{Type: agents.EventMessage, Timestamp: tLater, Replayed: true, Message: &agents.MessagePayload{Role: "assistant", Text: "a1", Final: true}},
			{Type: agents.EventMessage, Timestamp: tLater, Replayed: true, Message: &agents.MessagePayload{Role: "user", Text: "q2", Final: true}},
			{Type: agents.EventMessage, Timestamp: tLater.Add(time.Second), Replayed: true, Message: &agents.MessagePayload{Role: "assistant", Text: "a2", Final: true}},
		},
	}
	env.fake.mu.Unlock()

	reloaded, err := env.svc.ReloadHistory(context.Background(), env.projectID, session.ID)
	if err != nil {
		t.Fatalf("ReloadHistory append: %v", err)
	}
	if len(reloaded.Events) != 4 {
		t.Fatalf("ReloadHistory events = %d, want 4", len(reloaded.Events))
	}
	if !reloaded.Events[0].Timestamp.Equal(t0) || !reloaded.Events[1].Timestamp.Equal(t1) {
		t.Errorf("prefix timestamps overwritten: [%v, %v], want [%v, %v]", reloaded.Events[0].Timestamp, reloaded.Events[1].Timestamp, t0, t1)
	}

	// 2. Agent failure during ReloadHistory must preserve DB history untouched.
	env.fake.mu.Lock()
	env.fake.historyErr = errors.New("reload broken")
	env.fake.mu.Unlock()
	if _, err := env.svc.ReloadHistory(context.Background(), env.projectID, session.ID); !errors.Is(err, ErrBackendFailed) {
		t.Fatalf("ReloadHistory failure err = %v, want ErrBackendFailed", err)
	}
	afterErr, err := env.svc.History(context.Background(), env.projectID, session.ID)
	if err != nil || len(afterErr.Events) != 4 {
		t.Fatalf("DB history corrupted after failed ReloadHistory: (%d, %v)", len(afterErr.Events), err)
	}

	// 3. Diverged prefix -> ReloadHistory replaces session history cleanly.
	env.fake.mu.Lock()
	env.fake.historyErr = nil
	env.fake.historyResult = agents.HistoryResult{
		Events: []agents.NormalizedEvent{
			{Type: agents.EventMessage, Timestamp: tLater, Replayed: true, Message: &agents.MessagePayload{Role: "user", Text: "rewritten", Final: true}},
		},
	}
	env.fake.mu.Unlock()
	replaced, err := env.svc.ReloadHistory(context.Background(), env.projectID, session.ID)
	if err != nil {
		t.Fatalf("ReloadHistory replace: %v", err)
	}
	if len(replaced.Events) != 1 || replaced.Events[0].Message.Text != "rewritten" {
		t.Fatalf("replaced = %+v, want rewritten single event", replaced.Events)
	}
}

func TestReloadHistoryHTTPHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	env := newTestEnv(t)
	router := gin.New()
	env.svc.RegisterRoutes(router)
	session := createNativeSession(t, env, "native-http-reload")

	env.fake.mu.Lock()
	env.fake.historyResult = agents.HistoryResult{
		Events: []agents.NormalizedEvent{
			{Type: agents.EventMessage, Timestamp: time.Now().UTC(), Replayed: true, Message: &agents.MessagePayload{Role: "user", Text: "synced", Final: true}},
		},
	}
	env.fake.mu.Unlock()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/projects/%d/sessions/%s/history/reload", env.projectID, session.ID), nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST reload status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Events []agents.NormalizedEvent `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(payload.Events) != 1 || payload.Events[0].Message.Text != "synced" {
		t.Fatalf("payload = %+v, want synced event", payload)
	}
}
