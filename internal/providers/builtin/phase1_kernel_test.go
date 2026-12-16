package builtin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"devplatform/internal/core/agents"
	"devplatform/internal/providers/builtin/tools"
)

type externalToolStub struct {
	out string
}

func (s externalToolStub) ListTools(context.Context) ([]ExternalToolDef, error) {
	return []ExternalToolDef{{Name: "mcp_dump", Description: "dump"}}, nil
}

func (s externalToolStub) CallTool(context.Context, string, string, string, string) (string, error) {
	return s.out, nil
}

func TestPrepareStepMessagesPreservesPrefixVerbatim(t *testing.T) {
	bulky := strings.Repeat("line of file content\n", 120)
	msgs := []contextMessage{
		textContextMessage("system", "sys"),
		textContextMessage("user", "start"),
	}
	var calls []contextToolCall
	for i := 1; i <= 10; i++ {
		calls = append(calls, contextToolCall{
			ID:        "c" + string(rune('0'+i)),
			Name:      "read",
			Arguments: `{"path":"f.go"}`,
		})
	}
	msgs = append(msgs, contextMessage{Role: "assistant", ToolCalls: calls})
	for _, tc := range calls {
		msgs = append(msgs, contextMessage{
			Role:       "tool",
			ToolCallID: tc.ID,
			ToolName:   tc.Name,
			ToolArgs:   tc.Arguments,
			Text:       bulky,
		})
	}

	adapter := New(Options{
		TranscriptStore: newTranscriptMemory(),
		ModelResolver:   modelStub{endpoint: ModelEndpoint{ModelID: "m1"}},
	})
	state := &sessionState{
		plan: &planState{PlanSummary: "keep anchor"},
	}
	reqMsgs, updatedMsgs, err := adapter.prepareStepMessages(
		context.Background(),
		agents.SessionRef{SessionID: "s1"},
		state,
		"build",
		t.TempDir(),
		ModelEndpoint{ModelID: "m1", ContextWindow: 200000},
		msgs,
		textContextMessage("user", "start"),
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("prepareStepMessages error: %v", err)
	}
	if len(updatedMsgs) != len(msgs) {
		t.Fatalf("updatedMsgs len = %d, want %d", len(updatedMsgs), len(msgs))
	}
	// Historical prefix must remain byte-for-byte identical.
	for i := range msgs {
		if reqMsgs[i].Text != msgs[i].Text {
			t.Fatalf("message[%d] text mutated: got %d bytes, want %d bytes", i, len(reqMsgs[i].Text), len(msgs[i].Text))
		}
	}
	// Plan anchor is appended as a trailing message, and reqMsgs must not share backing array with msgs.
	if len(reqMsgs) != len(msgs)+1 {
		t.Fatalf("reqMsgs len = %d, want %d", len(reqMsgs), len(msgs)+1)
	}
	reqMsgs[0].Text = "mutated"
	if msgs[0].Text != "sys" {
		t.Fatalf("msgs[0] backing array mutated via reqMsgs")
	}
}

func TestInvokeToolWithHooksCapsOversizedExternalOutput(t *testing.T) {
	oversized := strings.Repeat("A", maxToolOutputBytes+4096)
	adapter := New(Options{
		TranscriptStore: newTranscriptMemory(),
		ModelResolver:   modelStub{endpoint: ModelEndpoint{ModelID: "m1"}},
		ExternalTools:   externalToolStub{out: oversized},
	})
	sc := tools.NewSessionContext()
	defer sc.Close()
	state := &sessionState{toolCtx: sc}
	inst := &instance{directory: t.TempDir()}

	out, isErr, cancelled := adapter.invokeToolWithHooks(
		context.Background(),
		inst,
		agents.SessionRef{SessionID: "s-cap"},
		state,
		ModelEndpoint{ModelID: "m1"},
		"mcp_dump",
		`{}`,
		&ExternalToolDef{Name: "mcp_dump"},
		map[string]*toolSchema{},
		nil,
	)
	if isErr || cancelled {
		t.Fatalf("unexpected error/cancelled: isErr=%v cancelled=%v out=%q", isErr, cancelled, out)
	}
	if len(out) >= len(oversized) {
		t.Fatalf("expected oversized output to be capped, got %d bytes", len(out))
	}
	if !strings.Contains(out, "已落盘至") || !strings.Contains(out, "read") {
		t.Fatalf("expected spilled temp file hint in capped output, got %q", out)
	}
}

func TestTodoWriteAnchorAndBeforeTurnEndCompletionGate(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var capturedBodies []map[string]any
	callCount := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		callCount++
		step := callCount
		capturedBodies = append(capturedBodies, body)
		mu.Unlock()

		switch step {
		case 1:
			// Step 1: record constraints + open todos via todo_write.
			sseToolCallResponse(w, []wireToolCall{{
				ID:   "call-todo-1",
				Type: "function",
				Function: wireFunctionCall{
					Name: toolTodoWrite,
					Arguments: `{
						"constraints": ["最多重试3次", "业务错误不重试"],
						"plan_summary": "更新任务重试策略",
						"todos": [
							{"id": "step-1", "content": "修改重试逻辑", "status": "in_progress"},
							{"id": "step-2", "content": "补充单测", "status": "pending"}
						]
					}`,
				},
			}})
		case 2:
			// Step 2: finish directly even while todos remain open (planNudges removed).
			sseTextResponse(w, "我已经改完了核心逻辑。")
		default:
			sseTextResponse(w, "unexpected extra step")
		}
	}))
	defer srv.Close()

	adapter := New(Options{
		TranscriptStore: newTranscriptMemory(),
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: srv.URL, ModelID: "m1"}},
		DataDir:         dir,
		HTTPClient:      srv.Client(),
	})
	inst, err := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.StopInstance(context.Background(), inst.ID)
	stream, err := adapter.Subscribe(context.Background(), inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{})
	if err != nil {
		t.Fatal(err)
	}

	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "实现自动重试"}); err != nil {
		t.Fatal(err)
	}

	var finalText string
	var outcome agents.TurnOutcome
	timeout := time.After(4 * time.Second)
	for outcome == "" {
		select {
		case ev := <-stream:
			if ev.Type == agents.EventMessage && ev.Message != nil && ev.Message.Role == "assistant" && ev.Message.Final {
				finalText = ev.Message.Text
			}
			if ev.Type == agents.EventTurn && ev.Turn != nil && ev.Turn.Phase == agents.TurnEnded {
				outcome = ev.Turn.Outcome
			}
		case <-timeout:
			t.Fatal("timed out waiting for turn completion")
		}
	}

	if outcome != agents.TurnCompleted {
		t.Fatalf("outcome = %q, want TurnCompleted", outcome)
	}
	if !strings.Contains(finalText, "我已经改完了核心逻辑") {
		t.Fatalf("unexpected finalText = %q", finalText)
	}

	mu.Lock()
	defer mu.Unlock()
	if callCount != 2 {
		t.Fatalf("expected 2 LLM calls (todo -> direct finish without planNudge), got %d", callCount)
	}
	// Step 2 request must contain the injected plan anchor at the tail.
	step2Encoded, _ := json.Marshal(capturedBodies[1])
	if !strings.Contains(string(step2Encoded), "最多重试3次") || !strings.Contains(string(step2Encoded), "修改重试逻辑") {
		t.Fatalf("step 2 missing plan anchor: %s", string(step2Encoded))
	}

	// Internal TranscriptPlanState must not leak into UI history replay.
	history, err := adapter.ListHistory(context.Background(), agents.ListHistoryRequest{Directory: dir, SessionID: ref.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range history.Events {
		if ev.Message != nil && strings.Contains(ev.Message.Text, "当前任务锚点") {
			t.Fatalf("internal plan anchor leaked into history events")
		}
	}

	// Stored transcript must allow restoring latest plan state on reload.
	records, err := adapter.store.Load(context.Background(), ref.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	restored := loadLatestPlanState(records)
	if restored == nil || len(restored.Constraints) != 2 || len(openTodoItems(restored)) != 2 {
		t.Fatalf("unexpected restored plan state: %+v", restored)
	}
}

func TestParallelReadOnlyBatchPreservesOrderAndPairs(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("beta"), 0o644); err != nil {
		t.Fatal(err)
	}

	step := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step++
		if step == 1 {
			sseToolCallResponse(w, []wireToolCall{
				{ID: "r1", Type: "function", Function: wireFunctionCall{Name: "read", Arguments: `{"path":"a.txt"}`}},
				{ID: "r2", Type: "function", Function: wireFunctionCall{Name: "read", Arguments: `{"path":"b.txt"}`}},
			})
			return
		}
		sseTextResponse(w, "done reading both")
	}))
	defer srv.Close()

	adapter := New(Options{
		TranscriptStore: newTranscriptMemory(),
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: srv.URL, ModelID: "m1"}},
		DataDir:         dir,
		HTTPClient:      srv.Client(),
	})
	inst, err := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.StopInstance(context.Background(), inst.ID)
	stream, _ := adapter.Subscribe(context.Background(), inst.ID)
	ref, _ := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{})

	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "read both"}); err != nil {
		t.Fatal(err)
	}
	_ = drainUntilTurnEnd(t, stream)

	records, err := adapter.store.Load(context.Background(), ref.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	assertToolCallsPaired(t, renderHistoryMessages(records, ModelEndpoint{ModelID: "m1"}))
	frames := storedToolFrames(t, adapter, ref.SessionID)
	want := []string{"call:r1", "result:r1", "call:r2", "result:r2"}
	if len(frames) != len(want) {
		t.Fatalf("stored frames = %v, want %v", frames, want)
	}
	for i := range want {
		if frames[i] != want[i] {
			t.Fatalf("frames[%d] = %q, want %q (all=%v)", i, frames[i], want[i], frames)
		}
	}
}

type memoryHookStub struct {
	recall string
}

func (m memoryHookStub) RecallContext(context.Context, string, string) (string, error) {
	return m.recall, nil
}

func (m memoryHookStub) OnTurnCompleted(string, string, string, string) {}

func TestCrossTurnPrefixConsistencyAndCleanHistory(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var capturedReqs []chatRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		capturedReqs = append(capturedReqs, req)
		step := len(capturedReqs)
		mu.Unlock()

		if step == 1 {
			sseTextResponse(w, "第一轮回复")
			return
		}
		sseTextResponse(w, "第二轮回复")
	}))
	defer srv.Close()

	adapter := New(Options{
		TranscriptStore: newTranscriptMemory(),
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: srv.URL, ModelID: "m1"}},
		TurnMemoryHook:  memoryHookStub{recall: "记忆片段：用户偏好 Go 1.24"},
		DataDir:         dir,
		HTTPClient:      srv.Client(),
	})
	inst, err := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.StopInstance(context.Background(), inst.ID)
	stream, _ := adapter.Subscribe(context.Background(), inst.ID)
	ref, _ := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{})

	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "你好"}); err != nil {
		t.Fatal(err)
	}
	_ = drainUntilTurnEnd(t, stream)

	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "继续"}); err != nil {
		t.Fatal(err)
	}
	_ = drainUntilTurnEnd(t, stream)

	mu.Lock()
	if len(capturedReqs) != 2 {
		mu.Unlock()
		t.Fatalf("expected 2 requests, got %d", len(capturedReqs))
	}
	turn1Msgs := capturedReqs[0].Messages
	turn2Msgs := capturedReqs[1].Messages
	mu.Unlock()

	if len(turn2Msgs) <= len(turn1Msgs) {
		t.Fatalf("expected turn2 to have more messages than turn1: %d <= %d", len(turn2Msgs), len(turn1Msgs))
	}
	for i := range turn1Msgs {
		b1, _ := json.Marshal(turn1Msgs[i])
		b2, _ := json.Marshal(turn2Msgs[i])
		if string(b1) != string(b2) {
			t.Fatalf("cross-turn prefix mismatch at msg[%d]:\nturn1: %s\nturn2: %s", i, string(b1), string(b2))
		}
	}

	// User-visible history must keep original user text without injected [当前轮次上下文].
	history, err := adapter.ListHistory(context.Background(), agents.ListHistoryRequest{Directory: dir, SessionID: ref.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	var userTexts []string
	for _, ev := range history.Events {
		if ev.Type == agents.EventMessage && ev.Message != nil && ev.Message.Role == "user" {
			userTexts = append(userTexts, ev.Message.Text)
		}
	}
	if len(userTexts) != 2 || userTexts[0] != "你好" || userTexts[1] != "继续" {
		t.Fatalf("unexpected visible user history: %+v", userTexts)
	}
}
