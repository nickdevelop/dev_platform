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

	"devplatform/internal/core/agents"
)

func TestPlanModeBlocksMutationsAndAllowsTransitionToBuild(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var prompts []string
	step := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		encoded, _ := json.Marshal(req)
		mu.Lock()
		step++
		cur := step
		prompts = append(prompts, string(encoded))
		mu.Unlock()

		switch cur {
		case 1:
			// In Plan mode, attempt to write a file -> must be hard-blocked by kernel.
			sseToolCallResponse(w, []wireToolCall{{
				ID:       "p-write",
				Type:     "function",
				Function: wireFunctionCall{Name: "write", Arguments: `{"path":"main.go","content":"package main\n"}`},
			}})
		case 2:
			// Still in Plan mode: record plan in todo_write with pending items.
			sseToolCallResponse(w, []wireToolCall{{
				ID:   "p-todo",
				Type: "function",
				Function: wireFunctionCall{
					Name: toolTodoWrite,
					Arguments: `{
						"constraints": ["只读规划不得改文件"],
						"plan_summary": "新增 hello.go",
						"todos": [{"id":"s1","content":"创建 hello.go","status":"pending"}]
					}`,
				},
			}})
		case 3:
			// Plan mode finishes without running pending todo (must NOT nag in plan mode!).
			sseTextResponse(w, "方案已整理好，请确认后切至 Build 模式。")
		case 4:
			// Turn 2 (Build mode): mark todo completed and write valid file + verify.
			sseToolCallResponse(w, []wireToolCall{{
				ID:       "b-write",
				Type:     "function",
				Function: wireFunctionCall{Name: "write", Arguments: `{"path":"hello.go","content":"package main\nfunc Hello() {}\n"}`},
			}})
		case 5:
			sseToolCallResponse(w, []wireToolCall{
				{ID: "b-todo", Type: "function", Function: wireFunctionCall{Name: toolTodoWrite, Arguments: `{"todos":[{"id":"s1","content":"创建 hello.go","status":"completed"}]}`}},
				{ID: "b-bash", Type: "function", Function: wireFunctionCall{Name: "bash", Arguments: `{"command":"echo verified"}`}},
			})
		default:
			sseTextResponse(w, "Build 模式已落地并验证。")
		}
	}))
	defer srv.Close()

	adapter := New(Options{
		TranscriptStore: newTranscriptMemory(),
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: srv.URL, ModelID: "m1"}},
		PermissionMode:  func() string { return PermissionModeAuto },
		DataDir:         dir,
		HTTPClient:      srv.Client(),
	})
	if !adapter.Capabilities().PlanMode {
		t.Fatalf("expected builtin Capabilities.PlanMode to be true")
	}

	inst, _ := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: dir})
	defer adapter.StopInstance(context.Background(), inst.ID)
	stream, _ := adapter.Subscribe(context.Background(), inst.ID)
	ref, _ := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{ExecutionMode: "plan"})

	// Turn 1: Plan mode
	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "先做个规划", ExecutionMode: "plan"}); err != nil {
		t.Fatal(err)
	}
	events1 := drainUntilTurnEnd(t, stream)
	var blockedOutput string
	for _, ev := range events1 {
		if ev.Type == agents.EventToolResult && ev.ToolResult != nil && ev.ToolResult.CallID == "p-write" {
			blockedOutput = ev.ToolResult.Output
		}
	}
	if !strings.Contains(blockedOutput, "Plan") {
		t.Fatalf("expected Plan mode block message for p-write, got %q", blockedOutput)
	}
	if _, err := os.Stat(filepath.Join(dir, "main.go")); !os.IsNotExist(err) {
		t.Fatalf("main.go must not be created in Plan mode")
	}

	// Turn 2: Switch to Build mode; locked plan anchor must still be injected.
	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "同意方案，开始执行", ExecutionMode: "build"}); err != nil {
		t.Fatal(err)
	}
	_ = drainUntilTurnEnd(t, stream)

	if _, err := os.Stat(filepath.Join(dir, "hello.go")); err != nil {
		t.Fatalf("hello.go should be created in Build mode: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(prompts) < 4 || !strings.Contains(prompts[3], "只读规划不得改文件") {
		t.Fatalf("Build mode turn should inherit locked plan constraints")
	}
}

func TestPostEditSyntaxCheckAndVerificationGate(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var bodies []string
	step := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		raw, _ := json.Marshal(req)
		mu.Lock()
		step++
		cur := step
		bodies = append(bodies, string(raw))
		mu.Unlock()

		switch cur {
		case 1:
			// Write broken Go syntax -> Stage 1 post-edit check must warn immediately.
			sseToolCallResponse(w, []wireToolCall{{
				ID:       "w-bad",
				Type:     "function",
				Function: wireFunctionCall{Name: "write", Arguments: `{"path":"bad.go","content":"package main\nfunc Broken( {\n"}`},
			}})
		case 2:
			// Fix Go syntax -> Stage 1 passes cleanly.
			sseToolCallResponse(w, []wireToolCall{{
				ID:       "w-good",
				Type:     "function",
				Function: wireFunctionCall{Name: "write", Arguments: `{"path":"bad.go","content":"package main\nfunc Fixed() {}\n"}`},
			}})
		case 3:
			// Try to finish without running verification -> Stage 2 BeforeTurnEnd gate nudges.
			sseTextResponse(w, "改好了。")
		case 4:
			// Run verification command after nudge.
			sseToolCallResponse(w, []wireToolCall{{
				ID:       "b-check",
				Type:     "function",
				Function: wireFunctionCall{Name: "bash", Arguments: `{"command":"echo ok"}`},
			}})
		default:
			sseTextResponse(w, "已验证通过。")
		}
	}))
	defer srv.Close()

	adapter := New(Options{
		TranscriptStore: newTranscriptMemory(),
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: srv.URL, ModelID: "m1"}},
		PermissionMode:  func() string { return PermissionModeAuto },
		DataDir:         dir,
		HTTPClient:      srv.Client(),
	})
	inst, _ := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: dir})
	defer adapter.StopInstance(context.Background(), inst.ID)
	stream, _ := adapter.Subscribe(context.Background(), inst.ID)
	ref, _ := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{})

	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "写 bad.go"}); err != nil {
		t.Fatal(err)
	}
	events := drainUntilTurnEnd(t, stream)

	var badOut, goodOut string
	for _, ev := range events {
		if ev.Type == agents.EventToolResult && ev.ToolResult != nil {
			if ev.ToolResult.CallID == "w-bad" {
				badOut = ev.ToolResult.Output
			}
			if ev.ToolResult.CallID == "w-good" {
				goodOut = ev.ToolResult.Output
			}
		}
	}
	if !strings.Contains(badOut, "改后语法检查警告") {
		t.Fatalf("expected post-edit syntax warning on broken Go file, got %q", badOut)
	}
	if strings.Contains(goodOut, "改后语法检查警告") {
		t.Fatalf("unexpected syntax warning on valid Go file: %q", goodOut)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 5 {
		t.Fatalf("expected 5 steps (bad write -> fix -> early finish -> bash verify -> final), got %d", len(bodies))
	}
	if !strings.Contains(bodies[3], "尚未运行编译、类型检查或测试命令") {
		t.Fatalf("expected Stage 2 verification gate nudge in step 4, got %s", bodies[3])
	}
}

func TestSafeReadOnlyBashSkipsConfirmApproval(t *testing.T) {
	dir := t.TempDir()
	step := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step++
		if step == 1 {
			sseToolCallResponse(w, []wireToolCall{{
				ID:       "ro-bash",
				Type:     "function",
				Function: wireFunctionCall{Name: "bash", Arguments: `{"command":"pwd"}`},
			}})
			return
		}
		sseTextResponse(w, "目录已确认。")
	}))
	defer srv.Close()

	adapter := New(Options{
		TranscriptStore: newTranscriptMemory(),
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: srv.URL, ModelID: "m1"}},
		PermissionMode:  func() string { return PermissionModeConfirm },
		DataDir:         dir,
		HTTPClient:      srv.Client(),
	})
	inst, _ := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: dir})
	defer adapter.StopInstance(context.Background(), inst.ID)
	stream, _ := adapter.Subscribe(context.Background(), inst.ID)
	ref, _ := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{})

	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "查看当前目录"}); err != nil {
		t.Fatal(err)
	}
	events := drainUntilTurnEnd(t, stream)
	for _, ev := range events {
		if ev.Type == agents.EventInteraction {
			t.Fatalf("read-only bash command 'pwd' should not raise permission card in confirm mode")
		}
	}
}
