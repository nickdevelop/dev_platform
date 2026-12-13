package sessions

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"devplatform/internal/app/database"
	"devplatform/internal/app/sessions/store"
	"devplatform/internal/core/agents"
	coremcp "devplatform/internal/core/mcp"
)

func TestMCPProviderSessionReadInlineAndFiltered(t *testing.T) {
	env, session := historyPageSession(t)
	observed := time.Now().UTC()

	env.fake.mu.Lock()
	env.fake.historyResult = agents.HistoryResult{
		Events: []agents.NormalizedEvent{
			{Type: agents.EventMessage, Timestamp: observed, Replayed: true, Message: &agents.MessagePayload{Role: "user", Text: "第一轮问题", Final: true}},
			{Type: agents.EventThinking, Timestamp: observed.Add(time.Second), Replayed: true, Thinking: &agents.ThinkingPayload{Text: "内部思考不应导出", Final: true}},
			{Type: agents.EventToolCall, Timestamp: observed.Add(2 * time.Second), Replayed: true, ToolCall: &agents.ToolCallPayload{CallID: "c1", Name: "bash"}},
			{Type: agents.EventToolResult, Timestamp: observed.Add(3 * time.Second), Replayed: true, ToolResult: &agents.ToolResultPayload{CallID: "c1", Output: "工具输出不应导出"}},
			{Type: agents.EventMessage, Timestamp: observed.Add(4 * time.Second), Replayed: true, Message: &agents.MessagePayload{Role: "assistant", Text: "第一轮回答", Final: true}},
			{Type: agents.EventMessage, Timestamp: observed.Add(5 * time.Second), Replayed: true, Message: &agents.MessagePayload{Role: "user", Text: "第二轮问题", Final: true}},
			{Type: agents.EventMessage, Timestamp: observed.Add(6 * time.Second), Replayed: true, Message: &agents.MessagePayload{Role: "assistant", Text: "第二轮回答", Final: true}},
		},
	}
	env.fake.mu.Unlock()

	provider := NewMCPProvider(env.svc)
	args, _ := json.Marshal(map[string]any{"session_id": session.ID})
	res, err := provider.CallTool(context.Background(), ToolSessionRead, args, coremcp.ExecutionMeta{})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("unexpected tool error: %+v", res)
	}
	text := res.Content[0].Text
	if !strings.Contains(text, "第一轮问题") || !strings.Contains(text, "第二轮回答") {
		t.Fatalf("expected user/assistant dialogue in output, got:\n%s", text)
	}
	if strings.Contains(text, "内部思考不应导出") || strings.Contains(text, "工具输出不应导出") {
		t.Fatalf("expected thinking/tool output to be stripped, got:\n%s", text)
	}

	// Test tail_turns=1
	tailArgs, _ := json.Marshal(map[string]any{"session_id": session.ID, "tail_turns": 1})
	tailRes, err := provider.CallTool(context.Background(), ToolSessionRead, tailArgs, coremcp.ExecutionMeta{})
	if err != nil {
		t.Fatalf("CallTool tail_turns: %v", err)
	}
	tailText := tailRes.Content[0].Text
	if strings.Contains(tailText, "第一轮问题") || !strings.Contains(tailText, "第二轮问题") {
		t.Fatalf("expected only last turn when tail_turns=1, got:\n%s", tailText)
	}
}

func TestMCPProviderSessionReadSpillsToTempFileWhenLarge(t *testing.T) {
	env, session := historyPageSession(t)
	observed := time.Now().UTC()
	longReply := strings.Repeat("这是一段很长的回复内容用于触发落盘阈值。", 30)

	env.fake.mu.Lock()
	env.fake.historyResult = agents.HistoryResult{
		Events: []agents.NormalizedEvent{
			{Type: agents.EventMessage, Timestamp: observed, Replayed: true, Message: &agents.MessagePayload{Role: "user", Text: "长会话问题一：请分析性能瓶颈", Final: true}},
			{Type: agents.EventMessage, Timestamp: observed.Add(time.Second), Replayed: true, Message: &agents.MessagePayload{Role: "assistant", Text: longReply, Final: true}},
			{Type: agents.EventMessage, Timestamp: observed.Add(2 * time.Second), Replayed: true, Message: &agents.MessagePayload{Role: "user", Text: "长会话问题二：给出优化清单", Final: true}},
			{Type: agents.EventMessage, Timestamp: observed.Add(3 * time.Second), Replayed: true, Message: &agents.MessagePayload{Role: "assistant", Text: longReply, Final: true}},
		},
	}
	env.fake.mu.Unlock()

	tempDir := t.TempDir()
	provider := &MCPProvider{
		service:         env.svc,
		inlineCharLimit: 200,
		tempDir:         tempDir,
	}
	args, _ := json.Marshal(map[string]any{"session_id": session.ID})
	res, err := provider.CallTool(context.Background(), ToolSessionRead, args, coremcp.ExecutionMeta{})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("unexpected tool error: %+v", res)
	}
	text := res.Content[0].Text
	expectedFile := filepath.Join(tempDir, "devplatform-session-"+sanitizeSessionFilename(session.ID)+".md")
	if !strings.Contains(text, expectedFile) {
		t.Fatalf("expected temp file path %s in output, got:\n%s", expectedFile, text)
	}
	if !strings.Contains(text, "长会话问题一") || !strings.Contains(text, "长会话问题二") {
		t.Fatalf("expected user turn line index in output, got:\n%s", text)
	}
	if !strings.Contains(text, "- L") {
		t.Fatalf("expected line number anchor '- L' in output, got:\n%s", text)
	}

	raw, err := os.ReadFile(expectedFile)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", expectedFile, err)
	}
	if !strings.Contains(string(raw), longReply) {
		t.Fatalf("expected full dialogue written to temp file")
	}
}

func TestListPagedFilteredByQueryKindAndSource(t *testing.T) {
	env := newTestEnv(t)
	now := time.Now().UTC()

	rows := []database.AgentSession{
		{ID: "ses-a1", ProjectID: env.projectID, Kind: "agent", Backend: "fake", InstanceID: "i1", NativeSessionID: "n1", Title: "登录鉴权重构", Status: "active", CreatedAt: now, UpdatedAt: now},
		{ID: "ses-b1", ProjectID: env.projectID, Kind: "agent", Backend: "fake", InstanceID: "i1", NativeSessionID: "n2", Title: "机器人重构通知", Source: "bot", Status: "active", CreatedAt: now, UpdatedAt: now},
		{ID: "ses-c1", ProjectID: env.projectID, Kind: "collab", Backend: "group-flow", InstanceID: "i1", NativeSessionID: "n3", Title: "团队重构讨论", Status: "active", CreatedAt: now, UpdatedAt: now},
		{ID: "ses-a2", ProjectID: env.projectID, Kind: "agent", Backend: "fake", InstanceID: "i1", NativeSessionID: "n4", Title: "首页样式微调", Status: "active", CreatedAt: now, UpdatedAt: now},
	}
	for _, r := range rows {
		if err := env.db.Create(&r).Error; err != nil {
			t.Fatalf("create row %s: %v", r.ID, err)
		}
	}

	list, total, err := env.svc.ListPagedFiltered(env.projectID, 20, 0, store.ListFilter{
		Query:         "重构",
		Kind:          "agent",
		ExcludeSource: "bot",
	})
	if err != nil {
		t.Fatalf("ListPagedFiltered: %v", err)
	}
	if total != 1 || len(list) != 1 || list[0].ID != "ses-a1" {
		t.Fatalf("got total=%d list=%+v, want only ses-a1", total, list)
	}
}
