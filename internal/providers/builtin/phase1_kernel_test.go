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
)

func TestMicroCompactPrunesOnlyStaleBulkyResults(t *testing.T) {
	bulky := strings.Repeat("line of file content\n", 120) // > 1500 chars
	short := "short ok"

	msgs := []contextMessage{
		textContextMessage("user", "start"),
		{Role: "assistant", ToolCalls: []contextToolCall{
			{ID: "c1", Name: "read", Arguments: `{"path":"old.go"}`},
			{ID: "c2", Name: "todo_write", Arguments: `{"todos":[]}`},
			{ID: "c3", Name: "bash", Arguments: `{"command":"echo ok"}`},
		}},
		{Role: "tool", ToolCallID: "c1", ToolName: "read", ToolArgs: `{"path":"old.go"}`, Text: bulky},
		{Role: "tool", ToolCallID: "c2", ToolName: "todo_write", ToolArgs: `{"todos":[]}`, Text: bulky},
		{Role: "tool", ToolCallID: "c3", ToolName: "bash", ToolArgs: `{"command":"echo ok"}`, Text: short},
		{Role: "assistant", ToolCalls: []contextToolCall{
			{ID: "c4", Name: "read", Arguments: `{"path":"recent1.go"}`},
			{ID: "c5", Name: "read", Arguments: `{"path":"recent2.go"}`},
			{ID: "c6", Name: "read", Arguments: `{"path":"recent3.go"}`},
			{ID: "c7", Name: "read", Arguments: `{"path":"recent4.go"}`},
			{ID: "c8", Name: "read", Arguments: `{"path":"recent5.go"}`},
			{ID: "c9", Name: "read", Arguments: `{"path":"recent6.go"}`},
		}},
		{Role: "tool", ToolCallID: "c4", ToolName: "read", ToolArgs: `{"path":"recent1.go"}`, Text: bulky},
		{Role: "tool", ToolCallID: "c5", ToolName: "read", ToolArgs: `{"path":"recent2.go"}`, Text: bulky},
		{Role: "tool", ToolCallID: "c6", ToolName: "read", ToolArgs: `{"path":"recent3.go"}`, Text: bulky},
		{Role: "tool", ToolCallID: "c7", ToolName: "read", ToolArgs: `{"path":"recent4.go"}`, Text: bulky},
		{Role: "tool", ToolCallID: "c8", ToolName: "read", ToolArgs: `{"path":"recent5.go"}`, Text: bulky},
		{Role: "tool", ToolCallID: "c9", ToolName: "read", ToolArgs: `{"path":"recent6.go"}`, Text: bulky},
	}

	pruned := microCompactMessages(msgs, defaultMicroCompactConfig())

	// Original slice must not be mutated.
	if msgs[2].Text != bulky {
		t.Fatalf("input slice mutated")
	}
	// c1 (older bulky read) must be pruned with target info.
	if !strings.Contains(pruned[2].Text, "已微压缩") || !strings.Contains(pruned[2].Text, "old.go") {
		t.Fatalf("c1 should be micro-compacted, got: %q", pruned[2].Text)
	}
	// c2 (protected todo_write) must stay untouched.
	if pruned[3].Text != bulky {
		t.Fatalf("todo_write should never be micro-compacted")
	}
	// c3 (short output) must stay untouched.
	if pruned[4].Text != short {
		t.Fatalf("short output should stay untouched, got %q", pruned[4].Text)
	}
	// Latest 6 tool outputs (c4..c9) must remain verbatim.
	for idx := 6; idx <= 11; idx++ {
		if pruned[idx].Text != bulky {
			t.Fatalf("recent tool output at %d should stay intact, got %q", idx, pruned[idx].Text)
		}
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
			// Step 2: attempt to finish early while todos remain open.
			sseTextResponse(w, "我已经改完了核心逻辑。")
		case 3:
			// Step 3 (after BeforeTurnEnd nudge): mark all todos completed.
			sseToolCallResponse(w, []wireToolCall{{
				ID:   "call-todo-2",
				Type: "function",
				Function: wireFunctionCall{
					Name: toolTodoWrite,
					Arguments: `{
						"todos": [
							{"id": "step-1", "content": "修改重试逻辑", "status": "completed"},
							{"id": "step-2", "content": "补充单测", "status": "completed"}
						]
					}`,
				},
			}})
		default:
			sseTextResponse(w, "全部步骤已完成并验证通过。")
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
	if !strings.Contains(finalText, "全部步骤已完成") {
		t.Fatalf("unexpected finalText = %q", finalText)
	}

	mu.Lock()
	defer mu.Unlock()
	if callCount != 4 {
		t.Fatalf("expected 4 LLM calls (todo -> early finish -> todo complete -> final), got %d", callCount)
	}
	// Step 2 request must contain the injected plan anchor at the tail.
	step2Encoded, _ := json.Marshal(capturedBodies[1])
	if !strings.Contains(string(step2Encoded), "最多重试3次") || !strings.Contains(string(step2Encoded), "修改重试逻辑") {
		t.Fatalf("step 2 missing plan anchor: %s", string(step2Encoded))
	}
	// Step 3 request must contain the open-todo nudge from BeforeTurnEnd.
	step3Encoded, _ := json.Marshal(capturedBodies[2])
	if !strings.Contains(string(step3Encoded), "仍有未完成的步骤") {
		t.Fatalf("step 3 missing BeforeTurnEnd todo nudge: %s", string(step3Encoded))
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
	if restored == nil || len(restored.Constraints) != 2 || len(openTodoItems(restored)) != 0 {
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
