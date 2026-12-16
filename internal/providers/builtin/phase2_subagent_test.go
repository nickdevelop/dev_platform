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

type multiModelResolver struct {
	mu        sync.Mutex
	endpoints map[string]ModelEndpoint
	resolved  []string
}

func (r *multiModelResolver) ListModels(_ context.Context) ([]agents.ModelInfo, error) {
	out := make([]agents.ModelInfo, 0, len(r.endpoints))
	for id := range r.endpoints {
		out = append(out, agents.ModelInfo{ID: id, Name: id, Enabled: true})
	}
	return out, nil
}

func (r *multiModelResolver) ResolveModel(_ context.Context, id string) (ModelEndpoint, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resolved = append(r.resolved, id)
	ep, ok := r.endpoints[id]
	if !ok {
		return ModelEndpoint{}, ErrNoModels
	}
	return ep, nil
}

func TestExploreSubagentIsolatedContextAndCustomModel(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "target.go"), []byte("package main\nfunc TargetFunc() int { return 42 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var mainModels []string
	var subModels []string
	var subTools [][]string

	mainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		mainModels = append(mainModels, req.Model)
		step := len(mainModels)
		mu.Unlock()

		if step == 1 {
			sseToolCallResponse(w, []wireToolCall{{
				ID:   "sub-1",
				Type: "function",
				Function: wireFunctionCall{
					Name: toolSubagent,
					Arguments: `{
						"role": "explore",
						"description": "定位 TargetFunc 实现",
						"prompt": "查找 TargetFunc 所在文件与返回值"
					}`,
				},
			}})
			return
		}
		sseTextResponse(w, "主 Agent 已收到探索报告。")
	}))
	defer mainSrv.Close()

	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		subModels = append(subModels, req.Model)
		step := len(subModels)
		var names []string
		for _, tool := range req.Tools {
			names = append(names, tool.Function.Name)
		}
		subTools = append(subTools, names)
		mu.Unlock()

		if step == 1 {
			sseToolCallResponse(w, []wireToolCall{{
				ID:       "sub-read-1",
				Type:     "function",
				Function: wireFunctionCall{Name: "read", Arguments: `{"path":"target.go"}`},
			}})
			return
		}
		sseTextResponse(w, "TargetFunc 位于 target.go 第 2 行，返回 42。")
	}))
	defer subSrv.Close()

	resolver := &multiModelResolver{
		endpoints: map[string]ModelEndpoint{
			"main-model":    {BaseURL: mainSrv.URL, ModelID: "main-model"},
			"explore-model": {BaseURL: subSrv.URL, ModelID: "explore-model"},
		},
	}

	adapter := New(Options{
		TranscriptStore: newTranscriptMemory(),
		ModelResolver:   resolver,
		DataDir:         dir,
		HTTPClient:      mainSrv.Client(),
		ResolveSubagentModel: func(role string) string {
			if role == SubagentRoleExplore {
				return "explore-model"
			}
			return ""
		},
	})
	inst, err := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.StopInstance(context.Background(), inst.ID)
	stream, _ := adapter.Subscribe(context.Background(), inst.ID)
	ref, _ := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{Model: "main-model"})

	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "帮我看看 TargetFunc", Model: "main-model"}); err != nil {
		t.Fatal(err)
	}

	var toolResultText string
	var outcome agents.TurnOutcome
	timeout := time.After(4 * time.Second)
	for outcome == "" {
		select {
		case ev := <-stream:
			if ev.Type == agents.EventToolResult && ev.ToolResult != nil && ev.ToolResult.CallID == "sub-1" {
				toolResultText = ev.ToolResult.Output
			}
			if ev.Type == agents.EventTurn && ev.Turn != nil && ev.Turn.Phase == agents.TurnEnded {
				outcome = ev.Turn.Outcome
			}
		case <-timeout:
			t.Fatal("timed out waiting for subagent turn")
		}
	}

	if outcome != agents.TurnCompleted {
		t.Fatalf("outcome = %q, want TurnCompleted", outcome)
	}
	if !strings.Contains(toolResultText, "explore-model") || !strings.Contains(toolResultText, "TargetFunc 位于 target.go") {
		t.Fatalf("unexpected subagent output: %q", toolResultText)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(subModels) != 2 || subModels[0] != "explore-model" {
		t.Fatalf("subagent should have used explore-model for 2 steps, got %v", subModels)
	}
	// Subagent must only receive read-only tools (no write/edit/bash/subagent).
	for _, toolName := range subTools[0] {
		switch toolName {
		case "read", "ls", "find", "grep":
		default:
			t.Fatalf("subagent exposed non-readonly tool %q", toolName)
		}
	}

	// Subagent internal read calls must NOT pollute parent session transcript.
	records, err := adapter.store.Load(context.Background(), ref.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range records {
		if rec.Kind == TranscriptToolCall && strings.Contains(string(rec.Payload), "sub-read-1") {
			t.Fatalf("subagent internal tool call leaked into parent transcript")
		}
	}
}

func TestExploreSubagentInheritsMainModelWhenUnconfigured(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var hits []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		hits = append(hits, req.Model)
		step := len(hits)
		mu.Unlock()

		switch step {
		case 1:
			sseToolCallResponse(w, []wireToolCall{{
				ID:       "sub-inherit",
				Type:     "function",
				Function: wireFunctionCall{Name: toolSubagent, Arguments: `{"description":"快速调研","prompt":"总结目录"}`},
			}})
		case 2:
			// Subagent step inheriting main model
			sseTextResponse(w, "目录为空。")
		default:
			sseTextResponse(w, "完成。")
		}
	}))
	defer srv.Close()

	adapter := New(Options{
		TranscriptStore: newTranscriptMemory(),
		ModelResolver:   modelStub{endpoint: ModelEndpoint{BaseURL: srv.URL, ModelID: "primary-model"}},
		DataDir:         dir,
		HTTPClient:      srv.Client(),
	})
	inst, _ := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: dir})
	defer adapter.StopInstance(context.Background(), inst.ID)
	stream, _ := adapter.Subscribe(context.Background(), inst.ID)
	ref, _ := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{})

	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "看一下"}); err != nil {
		t.Fatal(err)
	}
	_ = drainUntilTurnEnd(t, stream)

	mu.Lock()
	defer mu.Unlock()
	if len(hits) != 3 {
		t.Fatalf("expected 3 total model calls (main -> subagent -> main), got %v", hits)
	}
	for i, m := range hits {
		if m != "primary-model" {
			t.Fatalf("call %d used model %q, want primary-model", i, m)
		}
	}
}

func TestExploreSubagentForcesSummaryAtStepLimit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package main\nfunc Alpha() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.go"), []byte("package main\nfunc Beta() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	subCalls := 0
	var lastSubToolsCount int
	var lastSubSawLimitNotice bool

	mainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) <= 2 {
			sseToolCallResponse(w, []wireToolCall{{
				ID:       "sub-cap",
				Type:     "function",
				Function: wireFunctionCall{Name: toolSubagent, Arguments: `{"description":"深度探索","prompt":"读取 a.go 和 b.go"}`},
			}})
			return
		}
		sseTextResponse(w, "主代理已收到子代理强制汇总结论。")
	}))
	defer mainSrv.Close()

	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		subCalls++
		cur := subCalls
		lastSubToolsCount = len(req.Tools)
		raw, _ := json.Marshal(req.Messages)
		lastSubSawLimitNotice = strings.Contains(string(raw), "工具调用已关闭")
		mu.Unlock()

		switch cur {
		case 1:
			sseToolCallResponse(w, []wireToolCall{{
				ID:       "sr-1",
				Type:     "function",
				Function: wireFunctionCall{Name: "read", Arguments: `{"path":"a.go"}`},
			}})
		case 2:
			// Hits step cap=2 while still asking for tools.
			sseToolCallResponse(w, []wireToolCall{{
				ID:       "sr-2",
				Type:     "function",
				Function: wireFunctionCall{Name: "read", Arguments: `{"path":"b.go"}`},
			}})
		default:
			// Forced tool-free synthesis turn.
			sseTextResponse(w, "已汇总：a.go 含 Alpha()，b.go 含 Beta()。")
		}
	}))
	defer subSrv.Close()

	resolver := &multiModelResolver{
		endpoints: map[string]ModelEndpoint{
			"main-model": {BaseURL: mainSrv.URL, ModelID: "main-model"},
			"sub-model":  {BaseURL: subSrv.URL, ModelID: "sub-model"},
		},
	}

	adapter := New(Options{
		TranscriptStore:         newTranscriptMemory(),
		ModelResolver:           resolver,
		DataDir:                 dir,
		HTTPClient:              mainSrv.Client(),
		ResolveSubagentModel:    func(string) string { return "sub-model" },
		ResolveSubagentMaxSteps: func() int { return 2 },
	})
	inst, _ := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: dir})
	defer adapter.StopInstance(context.Background(), inst.ID)
	stream, _ := adapter.Subscribe(context.Background(), inst.ID)
	ref, _ := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{Model: "main-model"})

	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "探索代码", Model: "main-model"}); err != nil {
		t.Fatal(err)
	}

	events := drainUntilTurnEnd(t, stream)
	var subResult string
	for _, ev := range events {
		if ev.Type == agents.EventToolResult && ev.ToolResult != nil && ev.ToolResult.CallID == "sub-cap" {
			subResult = ev.ToolResult.Output
		}
	}
	if !strings.Contains(subResult, "已强制收口汇总") || !strings.Contains(subResult, "Alpha()") || !strings.Contains(subResult, "Beta()") {
		t.Fatalf("unexpected forced summary output: %q", subResult)
	}
	mu.Lock()
	defer mu.Unlock()
	if subCalls != 3 {
		t.Fatalf("expected 3 subagent LLM calls (2 tool steps + 1 forced summary), got %d", subCalls)
	}
	if lastSubToolsCount != 0 || !lastSubSawLimitNotice {
		t.Fatalf("final synthesis call must omit tools (%d) and carry closure notice (%v)", lastSubToolsCount, lastSubSawLimitNotice)
	}
}

func TestSubagentStopsEarlyOnDoomLoop(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dup.go"), []byte("package main\nfunc Dup() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	subCalls := 0
	var lastSubToolsCount int

	mainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) <= 2 {
			sseToolCallResponse(w, []wireToolCall{{
				ID:       "sub-doom",
				Type:     "function",
				Function: wireFunctionCall{Name: toolSubagent, Arguments: `{"description":"重复调用测试","prompt":"查看 dup.go"}`},
			}})
			return
		}
		sseTextResponse(w, "主代理已收到熔断汇总结论。")
	}))
	defer mainSrv.Close()

	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		subCalls++
		cur := subCalls
		lastSubToolsCount = len(req.Tools)
		mu.Unlock()

		// First 3 steps repeat identical read call; max steps is 10 so it must trip early at step 3.
		if cur <= 3 {
			sseToolCallResponse(w, []wireToolCall{{
				ID:       "sr-dup",
				Type:     "function",
				Function: wireFunctionCall{Name: "read", Arguments: `{"path":"dup.go"}`},
			}})
			return
		}
		sseTextResponse(w, "已熔断汇总：dup.go 包含 Dup()。")
	}))
	defer subSrv.Close()

	resolver := &multiModelResolver{
		endpoints: map[string]ModelEndpoint{
			"main-model": {BaseURL: mainSrv.URL, ModelID: "main-model"},
			"sub-model":  {BaseURL: subSrv.URL, ModelID: "sub-model"},
		},
	}

	adapter := New(Options{
		TranscriptStore:         newTranscriptMemory(),
		ModelResolver:           resolver,
		DataDir:                 dir,
		HTTPClient:              mainSrv.Client(),
		ResolveSubagentModel:    func(string) string { return "sub-model" },
		ResolveSubagentMaxSteps: func() int { return 10 },
	})
	inst, _ := adapter.StartInstance(context.Background(), agents.StartInstanceRequest{Directory: dir})
	defer adapter.StopInstance(context.Background(), inst.ID)
	stream, _ := adapter.Subscribe(context.Background(), inst.ID)
	ref, _ := adapter.CreateSession(context.Background(), inst.ID, agents.CreateSessionOptions{Model: "main-model"})

	if err := adapter.SendMessage(context.Background(), *ref, agents.SendMessageRequest{Text: "测试熔断", Model: "main-model"}); err != nil {
		t.Fatal(err)
	}

	events := drainUntilTurnEnd(t, stream)
	var subResult string
	for _, ev := range events {
		if ev.Type == agents.EventToolResult && ev.ToolResult != nil && ev.ToolResult.CallID == "sub-doom" {
			subResult = ev.ToolResult.Output
		}
	}
	if !strings.Contains(subResult, "防重复熔断") || !strings.Contains(subResult, "Dup()") {
		t.Fatalf("unexpected doom-loop summary output: %q", subResult)
	}
	mu.Lock()
	defer mu.Unlock()
	if subCalls != 4 {
		t.Fatalf("expected 4 subagent LLM calls (3 repeated steps + 1 forced summary), got %d", subCalls)
	}
	if lastSubToolsCount != 0 {
		t.Fatalf("final synthesis call must omit tools, got %d", lastSubToolsCount)
	}
}
