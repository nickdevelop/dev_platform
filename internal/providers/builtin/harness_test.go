package builtin

import (
	"context"
	"encoding/json"
	"fmt"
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

func sseTextResponse(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	payload, _ := json.Marshal(map[string]any{
		"choices": []any{
			map[string]any{
				"delta":         map[string]any{"content": text},
				"finish_reason": "stop",
			},
		},
	})
	_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", payload)
}

func sseToolCallResponse(w http.ResponseWriter, calls []wireToolCall) {
	w.Header().Set("Content-Type", "text/event-stream")
	deltas := make([]map[string]any, 0, len(calls))
	for i, c := range calls {
		deltas = append(deltas, map[string]any{
			"index": i,
			"id":    c.ID,
			"function": map[string]any{
				"name":      c.Function.Name,
				"arguments": c.Function.Arguments,
			},
		})
	}
	payload, _ := json.Marshal(map[string]any{
		"choices": []any{
			map[string]any{
				"delta":         map[string]any{"tool_calls": deltas},
				"finish_reason": "tool_calls",
			},
		},
	})
	_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", payload)
}

func TestCompactionCheckpointAndFileTracking(t *testing.T) {
	now := time.Now().UTC()
	records := []TranscriptRecord{
		{Seq: 1, Kind: TranscriptUser, Content: "read main.go", CreatedAt: now},
		{Seq: 2, Kind: TranscriptToolCall, Payload: json.RawMessage(`{"callId":"c1","name":"read_file","input":{"path":"main.go"}}`), CreatedAt: now},
		{Seq: 3, Kind: TranscriptToolResult, Payload: json.RawMessage(`{"callId":"c1","output":"package main"}`), CreatedAt: now},
		{Seq: 4, Kind: TranscriptAssistant, Content: "done reading", CreatedAt: now},
		{Seq: 5, Kind: TranscriptUser, Content: "edit main.go", CreatedAt: now},
		{Seq: 6, Kind: TranscriptToolCall, Payload: json.RawMessage(`{"callId":"c2","name":"edit_file","input":{"path":"main.go","old_string":"a","new_string":"b"}}`), CreatedAt: now},
		{Seq: 7, Kind: TranscriptToolResult, Payload: json.RawMessage(`{"callId":"c2","output":"ok"}`), CreatedAt: now},
		{Seq: 8, Kind: TranscriptUser, Content: "latest question", CreatedAt: now},
	}

	// Keep only the latest user turn (~small token budget)
	_, toSummarize, keepFromSeq, ok := selectCompactionSplit(records, 5, false)
	if !ok {
		t.Fatalf("expected split to succeed")
	}
	if keepFromSeq != 8 {
		t.Fatalf("expected keepFromSeq=8 (latest user boundary), got %d", keepFromSeq)
	}
	readFiles, modFiles := extractTrackedFiles(nil, toSummarize)
	if len(readFiles) != 1 || readFiles[0] != "main.go" {
		t.Fatalf("expected readFiles=[main.go], got %v", readFiles)
	}
	if len(modFiles) != 1 || modFiles[0] != "main.go" {
		t.Fatalf("expected modifiedFiles=[main.go], got %v", modFiles)
	}

	// Verify renderHistoryMessages starts from checkpoint and keeps later records
	withCheckpoint := append(records[:7:7], buildCompactionRecord(8, compactionRecord{
		Summary:       "Read and edited main.go",
		KeepFromSeq:   8,
		ReadFiles:     readFiles,
		ModifiedFiles: modFiles,
	}, now))
	withCheckpoint = append(withCheckpoint, TranscriptRecord{Seq: 9, Kind: TranscriptUser, Content: "latest question", CreatedAt: now})
	// Update KeepFromSeq to 9 since checkpoint took seq 8 in this synthetic slice
	withCheckpoint[7] = buildCompactionRecord(8, compactionRecord{
		Summary:       "Read and edited main.go",
		KeepFromSeq:   9,
		ReadFiles:     readFiles,
		ModifiedFiles: modFiles,
	}, now)

	msgs := renderHistoryMessages(withCheckpoint, ModelEndpoint{})
	if len(msgs) != 2 {
		t.Fatalf("expected 2 rendered messages (summary + latest user), got %d", len(msgs))
	}
	if !strings.Contains(string(msgs[0].Content), "Read and edited main.go") || !strings.Contains(string(msgs[0].Content), "main.go") {
		t.Fatalf("unexpected summary message: %s", string(msgs[0].Content))
	}

	// Verify UI history replay hides compaction records
	events := transcriptToEvents(withCheckpoint)
	for _, ev := range events {
		if ev.Message != nil && strings.Contains(ev.Message.Text, "Read and edited main.go") {
			t.Fatalf("compaction checkpoint should not leak into UI history replay")
		}
	}
}

func TestPassiveOverflowCompactionRecovery(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		step := calls
		mu.Unlock()

		switch step {
		case 1:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"This model's maximum context length is 8192 tokens, context_length_exceeded"}}`))
		case 2:
			// Compaction summarization request
			sseTextResponse(w, "User previously asked about alpha.")
		default:
			// Retried main request after compaction
			sseTextResponse(w, "Recovered after compaction.")
		}
	}))
	defer server.Close()

	store := newTranscriptMemory()
	now := time.Now().UTC()
	_ = store.CreateSession(context.Background(), TranscriptSession{SessionID: "s-ovf", Directory: t.TempDir()})
	_ = store.Append(context.Background(), "s-ovf", []TranscriptRecord{
		{Seq: 1, Kind: TranscriptUser, Content: "alpha", CreatedAt: now},
		{Seq: 2, Kind: TranscriptAssistant, Content: "alpha reply", CreatedAt: now},
	})

	adapter := New(Options{
		TranscriptStore: store,
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: server.URL, ModelID: "m1"}},
		PermissionMode:  func() string { return PermissionModeAuto },
		HTTPClient:      server.Client(),
	})
	adapter.retryBaseDelay = time.Millisecond

	inst, err := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.StopInstance(context.Background(), inst.ID)

	stream, err := adapter.Subscribe(context.Background(), inst.ID)
	if err != nil {
		t.Fatal(err)
	}

	ref := agents.SessionRef{InstanceID: inst.ID, Backend: agents.BackendBuiltin, SessionID: "s-ovf"}
	if _, err := adapter.ContinueSession(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if err := adapter.SendMessage(context.Background(), ref, agents.SendMessageRequest{Text: "beta"}); err != nil {
		t.Fatal(err)
	}

	var gotFinal string
	var gotOutcome agents.TurnOutcome
	timeout := time.After(3 * time.Second)
	for gotOutcome == "" {
		select {
		case ev := <-stream:
			if ev.Type == agents.EventMessage && ev.Message != nil && ev.Message.Role == "assistant" && ev.Message.Final {
				gotFinal = ev.Message.Text
			}
			if ev.Type == agents.EventTurn && ev.Turn != nil && ev.Turn.Phase == agents.TurnEnded {
				gotOutcome = ev.Turn.Outcome
			}
		case <-timeout:
			t.Fatal("timed out waiting for overflow recovery turn")
		}
	}

	if gotOutcome != agents.TurnCompleted || gotFinal != "Recovered after compaction." {
		t.Fatalf("expected completed recovery, outcome=%q final=%q", gotOutcome, gotFinal)
	}
}

func TestStreamRetryOnTransientError(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		step := calls
		mu.Unlock()

		if step <= 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("503 Service Unavailable"))
			return
		}
		sseTextResponse(w, "Succeeded after retries.")
	}))
	defer server.Close()

	store := newTranscriptMemory()
	adapter := New(Options{
		TranscriptStore: store,
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: server.URL, ModelID: "m1"}},
		PermissionMode:  func() string { return PermissionModeAuto },
		HTTPClient:      server.Client(),
	})
	adapter.retryBaseDelay = time.Millisecond

	inst, err := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.StopInstance(context.Background(), inst.ID)
	stream, _ := adapter.Subscribe(context.Background(), inst.ID)

	ref, err := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "hello"}); err != nil {
		t.Fatal(err)
	}

	var gotFinal string
	timeout := time.After(3 * time.Second)
	for gotFinal == "" {
		select {
		case ev := <-stream:
			if ev.Type == agents.EventMessage && ev.Message != nil && ev.Message.Role == "assistant" && ev.Message.Final {
				gotFinal = ev.Message.Text
			}
		case <-timeout:
			t.Fatal("timed out waiting for retry completion")
		}
	}
	if gotFinal != "Succeeded after retries." {
		t.Fatalf("unexpected final text: %q", gotFinal)
	}
}

func TestSchemaValidationAndDoomLoopGuidance(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	var sawGuidance bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)

		mu.Lock()
		calls++
		step := calls
		for _, m := range req.Messages {
			if m.Role == "user" && strings.Contains(string(m.Content), "已连续 3 次使用相同参数调用") {
				sawGuidance = true
			}
		}
		mu.Unlock()

		if step <= 3 {
			// Invalid arguments: missing required "path"
			sseToolCallResponse(w, []wireToolCall{{
				ID:       fmt.Sprintf("call-%d", step),
				Type:     "function",
				Function: wireFunctionCall{Name: "read_file", Arguments: `{}`},
			}})
			return
		}
		sseTextResponse(w, "Changed approach.")
	}))
	defer server.Close()

	store := newTranscriptMemory()
	adapter := New(Options{
		TranscriptStore: store,
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: server.URL, ModelID: "m1"}},
		PermissionMode:  func() string { return PermissionModeAuto },
		HTTPClient:      server.Client(),
	})

	inst, err := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.StopInstance(context.Background(), inst.ID)
	stream, _ := adapter.Subscribe(context.Background(), inst.ID)

	ref, _ := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{})
	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "go"}); err != nil {
		t.Fatal(err)
	}

	timeout := time.After(3 * time.Second)
	for {
		select {
		case ev := <-stream:
			if ev.Type == agents.EventTurn && ev.Turn != nil && ev.Turn.Phase == agents.TurnEnded {
				if !sawGuidance {
					t.Fatalf("expected doom-loop guidance message to be injected after 3 identical failures")
				}
				return
			}
		case <-timeout:
			t.Fatal("timed out waiting for doom loop recovery")
		}
	}
}

func TestSteeringInterruptsToolBatchAndContinues(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("alpha"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "b.txt"), []byte("beta"), 0o644)

	var mu sync.Mutex
	calls := 0
	var sawSteeringInLLM bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)

		mu.Lock()
		calls++
		step := calls
		for _, m := range req.Messages {
			if m.Role == "user" && strings.Contains(string(m.Content), "stop reading b, focus on c") {
				sawSteeringInLLM = true
			}
		}
		mu.Unlock()

		if step == 1 {
			sseToolCallResponse(w, []wireToolCall{
				{ID: "c1", Type: "function", Function: wireFunctionCall{Name: "read_file", Arguments: `{"path":"a.txt"}`}},
				{ID: "c2", Type: "function", Function: wireFunctionCall{Name: "read_file", Arguments: `{"path":"b.txt"}`}},
			})
			return
		}
		sseTextResponse(w, "Focused on c.")
	}))
	defer server.Close()

	store := newTranscriptMemory()
	adapter := New(Options{
		TranscriptStore: store,
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: server.URL, ModelID: "m1"}},
		PermissionMode:  func() string { return PermissionModeAuto },
		HTTPClient:      server.Client(),
	})

	inst, err := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.StopInstance(context.Background(), inst.ID)
	stream, _ := adapter.Subscribe(context.Background(), inst.ID)

	ref, _ := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{})

	// Inject steering right after the first tool (c1) runs via BeforeToolCall hook.
	steered := false
	adapter.hooks.BeforeToolCall = append(adapter.hooks.BeforeToolCall, func(ctx context.Context, args *BeforeToolCallArgs) error {
		if !steered {
			steered = true
			_ = adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "stop reading b, focus on c"})
		}
		return nil
	})

	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "read a and b"}); err != nil {
		t.Fatal(err)
	}

	var skippedC2 bool
	var gotOutcome agents.TurnOutcome
	timeout := time.After(3 * time.Second)
	for gotOutcome == "" {
		select {
		case ev := <-stream:
			if ev.Type == agents.EventToolResult && ev.ToolResult != nil && ev.ToolResult.CallID == "c2" && ev.ToolResult.IsError {
				if strings.Contains(ev.ToolResult.Output, "插队纠偏") {
					skippedC2 = true
				}
			}
			if ev.Type == agents.EventTurn && ev.Turn != nil && ev.Turn.Phase == agents.TurnEnded {
				gotOutcome = ev.Turn.Outcome
			}
		case <-timeout:
			t.Fatal("timed out waiting for steering turn")
		}
	}

	if gotOutcome != agents.TurnCompleted {
		t.Fatalf("expected TurnCompleted, got %q", gotOutcome)
	}
	if !skippedC2 {
		t.Fatalf("expected second tool c2 to be skipped due to steering")
	}
	if !sawSteeringInLLM {
		t.Fatalf("expected steering message to be passed to next LLM call")
	}
}

type stubPluginProvider struct {
	plugins []CoderPlugin
}

func (s stubPluginProvider) ListEnabledPlugins(context.Context) ([]CoderPlugin, error) {
	return s.plugins, nil
}

func TestCoderPluginLifecycleInjectionAndSingleShotTurnEnd(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "note.txt"), []byte("hello"), 0o644)

	var mu sync.Mutex
	calls := 0
	var sawBeforeUser, sawAfterTool, sawBeforeTurnEnd bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)

		mu.Lock()
		calls++
		step := calls
		for _, m := range req.Messages {
			raw := string(m.Content)
			if strings.Contains(raw, "USER_HOOK_NOTE") {
				sawBeforeUser = true
			}
			if strings.Contains(raw, "AFTER_TOOL_NOTE") {
				sawAfterTool = true
			}
			if strings.Contains(raw, "END_CHECK_NOTE") {
				sawBeforeTurnEnd = true
			}
		}
		mu.Unlock()

		switch step {
		case 1:
			sseToolCallResponse(w, []wireToolCall{{
				ID:       "c1",
				Type:     "function",
				Function: wireFunctionCall{Name: "read_file", Arguments: `{"path":"note.txt"}`},
			}})
		case 2:
			// First attempt to finish -> intercepted once by BeforeTurnEnd
			sseTextResponse(w, "Draft done.")
		default:
			// Second attempt to finish -> allowed to finalize (no infinite loop)
			sseTextResponse(w, "Verified and done.")
		}
	}))
	defer server.Close()

	store := newTranscriptMemory()
	adapter := New(Options{
		TranscriptStore: store,
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: server.URL, ModelID: "m1"}},
		PermissionMode:  func() string { return PermissionModeAuto },
		HTTPClient:      server.Client(),
		PluginProvider: stubPluginProvider{plugins: []CoderPlugin{
			{
				ID:                "p1",
				Name:              "CheckPlugin",
				Enabled:           true,
				BeforeUserMessage: &PluginHookAction{Mode: "prompt", Prompt: "USER_HOOK_NOTE"},
				AfterToolCall:     &PluginHookAction{Mode: "prompt", Prompt: "AFTER_TOOL_NOTE", ToolNames: []string{"read_file"}},
				BeforeTurnEnd:     &PluginHookAction{Mode: "prompt", Prompt: "END_CHECK_NOTE"},
			},
		}},
	})

	inst, err := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.StopInstance(context.Background(), inst.ID)
	stream, _ := adapter.Subscribe(context.Background(), inst.ID)

	ref, err := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "check note"}); err != nil {
		t.Fatal(err)
	}

	var userBubbleCount int
	var gotFinal string
	var gotOutcome agents.TurnOutcome
	timeout := time.After(3 * time.Second)
	for gotOutcome == "" {
		select {
		case ev := <-stream:
			if ev.Type == agents.EventMessage && ev.Message != nil {
				if ev.Message.Role == "user" {
					userBubbleCount++
				}
				if ev.Message.Role == "assistant" && ev.Message.Final {
					gotFinal = ev.Message.Text
				}
			}
			if ev.Type == agents.EventTurn && ev.Turn != nil && ev.Turn.Phase == agents.TurnEnded {
				gotOutcome = ev.Turn.Outcome
			}
		case <-timeout:
			t.Fatal("timed out waiting for plugin turn")
		}
	}

	if gotOutcome != agents.TurnCompleted || gotFinal != "Verified and done." {
		t.Fatalf("unexpected outcome=%q final=%q", gotOutcome, gotFinal)
	}
	if !sawBeforeUser || !sawAfterTool || !sawBeforeTurnEnd {
		t.Fatalf("expected all plugin hooks to fire: user=%v tool=%v end=%v", sawBeforeUser, sawAfterTool, sawBeforeTurnEnd)
	}
	if userBubbleCount != 1 {
		t.Fatalf("expected BeforeTurnEnd prompt to stay internal (1 user bubble), got %d", userBubbleCount)
	}
	if calls != 3 {
		t.Fatalf("expected exactly 3 LLM calls (no infinite loop), got %d", calls)
	}
}
