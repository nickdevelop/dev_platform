package builtin

import (
	"context"
	"encoding/json"
	"errors"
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

func TestRequiresApprovalPolicy(t *testing.T) {
	autoTools := []string{tools.ToolRead, tools.ToolGrep, tools.ToolFind, tools.ToolLS, tools.ToolAskUser}
	for _, name := range autoTools {
		if requiresApproval(name, nil) {
			t.Fatalf("expected %q to NOT require approval in confirm mode", name)
		}
	}

	gatedTools := []string{tools.ToolWrite, tools.ToolEdit, tools.ToolBash}
	for _, name := range gatedTools {
		if !requiresApproval(name, nil) {
			t.Fatalf("expected %q to require approval in confirm mode", name)
		}
	}

	if requiresApproval("memory_search", &ExternalToolDef{Name: "memory_search", RequireApproval: false}) {
		t.Fatal("expected internal memory tool to bypass approval")
	}
	if !requiresApproval("ext__tool", &ExternalToolDef{Name: "ext__tool", RequireApproval: true}) {
		t.Fatal("expected external MCP tool marked RequireApproval=true to require approval")
	}
}

func TestConfirmModeAutoRunsReadOnlyTools(t *testing.T) {
	workDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(workDir, "hello.txt"), []byte("hello grep target\n"), 0o644)

	step := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		step++
		if step == 1 {
			sse(w, map[string]any{
				"id": "c", "object": "chat.completion.chunk", "created": 1,
				"choices": []any{map[string]any{
					"delta": map[string]any{
						"tool_calls": []any{
							map[string]any{"index": 0, "id": "c-ls", "function": map[string]any{"name": "ls", "arguments": `{}`}},
							map[string]any{"index": 1, "id": "c-find", "function": map[string]any{"name": "find", "arguments": `{"pattern":"*.txt"}`}},
							map[string]any{"index": 2, "id": "c-grep", "function": map[string]any{"name": "grep", "arguments": `{"pattern":"hello"}`}},
							map[string]any{"index": 3, "id": "c-read", "function": map[string]any{"name": "read", "arguments": `{"path":"hello.txt"}`}},
						},
					},
				}},
			})
			return
		}
		sse(w, sseFinal())
	}))
	defer server.Close()

	adapter := New(Options{
		TranscriptStore: newTranscriptMemory(),
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: server.URL, ModelID: "m"}},
		PermissionMode:  func() string { return PermissionModeConfirm },
		DataDir:         t.TempDir(),
	})
	inst, err := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: workDir})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	defer adapter.StopInstance(context.Background(), inst.ID)

	ref, err := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	stream, err := adapter.Subscribe(context.Background(), inst.ID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "check files"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	events := drainUntilTurnEnd(t, stream)
	resultCount := 0
	for _, ev := range events {
		if ev.Type == agents.EventInteraction {
			t.Fatalf("unexpected approval interaction for read-only tools: %+v", ev.Interaction)
		}
		if ev.Type == agents.EventToolResult && ev.ToolResult != nil {
			if ev.ToolResult.IsError {
				t.Fatalf("unexpected error tool result: %+v", ev.ToolResult)
			}
			resultCount++
		}
	}
	if resultCount != 4 {
		t.Fatalf("expected 4 tool results, got %d", resultCount)
	}
}

func TestAskUserMultiQuestionFormFlow(t *testing.T) {
	workDir := t.TempDir()
	var mu sync.Mutex
	var toolOutputs []string
	step := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)

		mu.Lock()
		step++
		curr := step
		for _, m := range req.Messages {
			if m.Role == "tool" {
				toolOutputs = append(toolOutputs, string(m.Content))
			}
		}
		mu.Unlock()

		if curr == 1 {
			sse(w, map[string]any{
				"id": "c", "object": "chat.completion.chunk", "created": 1,
				"choices": []any{map[string]any{
					"delta": map[string]any{
						"tool_calls": []any{map[string]any{
							"index": 0, "id": "call-ask-1",
							"function": map[string]any{
								"name": "ask_user",
								"arguments": `{"questions":[` +
									`{"id":"db","header":"数据库","question":"选择哪种数据库？","options":[{"label":"SQLite","description":"轻量嵌入式"},{"label":"PostgreSQL"}]},` +
									`{"id":"features","header":"特性","question":"需要哪些能力？","options":[{"label":"审计"},{"label":"导出"}],"multiple":true}` +
									`]}`,
							},
						}},
					},
				}},
			})
			return
		}
		sse(w, sseFinal())
	}))
	defer server.Close()

	adapter := New(Options{
		TranscriptStore: newTranscriptMemory(),
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: server.URL, ModelID: "m"}},
		PermissionMode:  func() string { return PermissionModeConfirm },
		DataDir:         t.TempDir(),
	})
	inst, err := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: workDir})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	defer adapter.StopInstance(context.Background(), inst.ID)

	ref, err := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	stream, err := adapter.Subscribe(context.Background(), inst.ID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "帮我设计方案"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	var requested agents.InteractionPayload
	deadline := time.After(5 * time.Second)
	for requested.ID == "" {
		select {
		case ev := <-stream:
			if ev.Type == agents.EventInteraction && ev.Interaction != nil &&
				ev.Interaction.Kind == agents.InteractionForm &&
				ev.Interaction.Phase == agents.InteractionRequested {
				requested = *ev.Interaction
			}
			if ev.Type == agents.EventTurn && ev.Turn != nil && ev.Turn.Phase == agents.TurnEnded {
				t.Fatal("turn ended before ask_user interaction was requested")
			}
		case <-deadline:
			t.Fatal("timed out waiting for ask_user form interaction")
		}
	}

	if requested.Form == nil || requested.Form.Title != "数据库" {
		t.Fatalf("unexpected form payload: %+v", requested.Form)
	}
	var fields []formField
	if err := json.Unmarshal(requested.Form.Fields, &fields); err != nil {
		t.Fatalf("unmarshal form fields: %v", err)
	}
	if len(fields) != 2 || fields[0].Key != "db" || !fields[0].Custom || fields[1].Key != "features" || fields[1].Type != "multiselect" {
		t.Fatalf("unexpected form fields: %+v", fields)
	}

	forms, err := adapter.ListForms(context.Background(), *ref)
	if err != nil || len(forms) != 1 || forms[0].ID != requested.ID {
		t.Fatalf("ListForms = (%+v, %v)", forms, err)
	}

	if err := adapter.ReplyForm(context.Background(), *ref, requested.ID, map[string]any{
		"db":       "PostgreSQL",
		"features": []string{"审计", "导出"},
	}, ""); err != nil {
		t.Fatalf("ReplyForm: %v", err)
	}

	// Second reply must return ErrReplyExpired
	if err := adapter.ReplyForm(context.Background(), *ref, requested.ID, map[string]any{}, ""); !errors.Is(err, agents.ErrReplyExpired) {
		t.Fatalf("expected ErrReplyExpired on second ReplyForm, got: %v", err)
	}

	events := drainUntilTurnEnd(t, stream)
	sawResolved := false
	for _, ev := range events {
		if ev.Type == agents.EventInteraction && ev.Interaction != nil &&
			ev.Interaction.Kind == agents.InteractionForm &&
			ev.Interaction.Phase == agents.InteractionResolved &&
			ev.Interaction.ID == requested.ID {
			sawResolved = true
		}
	}
	if !sawResolved {
		t.Fatal("expected InteractionResolved event for ask_user form")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(toolOutputs) == 0 || !strings.Contains(toolOutputs[0], "PostgreSQL") || !strings.Contains(toolOutputs[0], "审计") {
		t.Fatalf("expected user form answers fed back to model, got: %v", toolOutputs)
	}
}

func TestAskUserAutoResolveFallbackAndInterrupt(t *testing.T) {
	// 1. AutoResolve fallback ("answer" key)
	out := formatAskUserAnswer(
		[]tools.AskUserQuestion{{ID: "q0", Question: "Which port?"}},
		[]string{"q0"},
		map[string]any{"answer": "使用默认端口即可"},
	)
	if !strings.Contains(out, "使用默认端口即可") {
		t.Fatalf("expected fallback answer in output, got: %s", out)
	}

	// 2. Interrupt while ask_user is pending
	workDir := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sse(w, map[string]any{
			"id": "c", "object": "chat.completion.chunk", "created": 1,
			"choices": []any{map[string]any{
				"delta": map[string]any{
					"tool_calls": []any{map[string]any{
						"index": 0, "id": "call-ask-int",
						"function": map[string]any{
							"name":      "ask_user",
							"arguments": `{"questions":[{"question":"Continue?"}]}`,
						},
					}},
				},
			}},
		})
	}))
	defer server.Close()

	adapter := New(Options{
		TranscriptStore: newTranscriptMemory(),
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: server.URL, ModelID: "m"}},
		PermissionMode:  func() string { return PermissionModeAuto },
		DataDir:         t.TempDir(),
	})
	inst, err := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: workDir})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.StopInstance(context.Background(), inst.ID)
	ref, _ := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{})
	stream, _ := adapter.Subscribe(context.Background(), inst.ID)
	_ = adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "ask"})

	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-stream:
			if ev.Type == agents.EventInteraction && ev.Interaction != nil && ev.Interaction.Phase == agents.InteractionRequested {
				goto doInterrupt
			}
		case <-deadline:
			t.Fatal("timed out waiting for ask_user form")
		}
	}
doInterrupt:
	if err := adapter.Interrupt(context.Background(), *ref); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	events := drainUntilTurnEnd(t, stream)
	var sawCancelled, sawResolved bool
	for _, ev := range events {
		if ev.Type == agents.EventTurn && ev.Turn != nil && ev.Turn.Phase == agents.TurnEnded && ev.Turn.Outcome == agents.TurnCancelled {
			sawCancelled = true
		}
		if ev.Type == agents.EventInteraction && ev.Interaction != nil && ev.Interaction.Kind == agents.InteractionForm && ev.Interaction.Phase == agents.InteractionResolved {
			sawResolved = true
		}
	}
	if !sawCancelled || !sawResolved {
		t.Fatalf("expected TurnCancelled (%v) and InteractionResolved (%v)", sawCancelled, sawResolved)
	}
	forms, err := adapter.ListForms(context.Background(), *ref)
	if err != nil || len(forms) != 0 {
		t.Fatalf("expected 0 pending forms after interrupt, got %+v (err=%v)", forms, err)
	}
}
