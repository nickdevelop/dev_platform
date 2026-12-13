package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"devplatform/internal/core/agents"
	coremcp "devplatform/internal/core/mcp"
)

// BuiltinMCPProviderSlug is the stable identifier for the built-in sessions MCP module.
const BuiltinMCPProviderSlug = "sessions"

// ToolSessionRead is the MCP tool name exposed to read referenced session transcripts.
const ToolSessionRead = "session_read"

const defaultSessionReadInlineLimit = 8000

// MCPProvider exposes referenced session reading as a coremcp.ToolProvider.
type MCPProvider struct {
	service         *Service
	inlineCharLimit int
	tempDir         string
}

// NewMCPProvider constructs an MCP ToolProvider backed by service.
func NewMCPProvider(service *Service) *MCPProvider {
	return &MCPProvider{
		service:         service,
		inlineCharLimit: defaultSessionReadInlineLimit,
	}
}

var _ coremcp.ToolProvider = (*MCPProvider)(nil)

func boolPtr(v bool) *bool { return &v }

// ListTools returns the built-in sessions MCP tool definitions.
func (p *MCPProvider) ListTools(_ context.Context) ([]coremcp.Tool, error) {
	return []coremcp.Tool{
		{
			Name:        ToolSessionRead,
			Description: "按会话 ID 读取被引用历史会话的纯对话内容（仅含用户提问与 Agent 回复）。当用户消息中出现 <referenced_session id=\"...\" /> 或需要追溯历史会话上下文时调用。",
			InputSchema: json.RawMessage(`{
				"type": "object",
				"properties": {
					"session_id": {"type": "string", "description": "目标会话 ID"},
					"tail_turns": {"type": "integer", "description": "可选：仅读取最后 N 轮对话（不传则读取完整会话并按长度自动决定直出或落盘）"}
				},
				"required": ["session_id"]
			}`),
			Annotations: &coremcp.ToolAnnotations{
				Title:        "读取引用会话",
				ReadOnlyHint: boolPtr(true),
			},
		},
	}, nil
}

// CallTool executes one built-in sessions MCP tool.
func (p *MCPProvider) CallTool(ctx context.Context, name string, args json.RawMessage, _ coremcp.ExecutionMeta) (coremcp.CallToolResult, error) {
	if p.service == nil {
		return coremcp.TextResult("会话服务未就绪", true), nil
	}
	if name != ToolSessionRead {
		return coremcp.TextResult(fmt.Sprintf("未知会话工具: %s", name), true), nil
	}

	var input struct {
		SessionID string `json:"session_id"`
		TailTurns int    `json:"tail_turns"`
	}
	if err := json.Unmarshal(args, &input); err != nil {
		return coremcp.TextResult(fmt.Sprintf("参数解析失败: %v", err), true), nil
	}

	sessionID := strings.TrimSpace(input.SessionID)
	if sessionID == "" {
		return coremcp.TextResult("session_id 不能为空", true), nil
	}
	if input.TailTurns < 0 {
		input.TailTurns = 0
	}

	out, err := p.readSession(ctx, sessionID, input.TailTurns)
	if err != nil {
		return coremcp.TextResult(err.Error(), true), nil
	}
	return coremcp.TextResult(out, false), nil
}

type dialogueEntry struct {
	role string
	text string
}

type userTurnIndex struct {
	seq     int
	line    int
	preview string
}

func (p *MCPProvider) readSession(ctx context.Context, sessionID string, tailTurns int) (string, error) {
	row, err := p.service.store.GetByID(sessionID)
	if err != nil {
		if errors.Is(err, ErrSessionNotFound) {
			return "", fmt.Errorf("未找到会话: %s", sessionID)
		}
		return "", fmt.Errorf("查询会话失败: %w", err)
	}
	if isCollabRow(row) {
		return "", fmt.Errorf("协同团队会话不支持作为单 Agent 对话引用: %s", sessionID)
	}

	history, err := p.service.HistoryPage(ctx, row.ProjectID, row.ID, HistoryOptions{
		IncludeImages: false,
	})
	if err != nil {
		return "", fmt.Errorf("读取会话历史失败: %w", err)
	}

	entries := extractDialogueEntries(history.Events)
	if tailTurns > 0 {
		entries = sliceTailTurns(entries, tailTurns)
	}
	if len(entries) == 0 {
		return fmt.Sprintf("会话 %s 暂无可用对话内容。", row.ID), nil
	}

	title := strings.TrimSpace(row.Title)
	if title == "" {
		title = "未命名会话"
	}
	updatedStr := row.UpdatedAt.Local().Format("2006-01-02 15:04:05")

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# 引用会话：%s\n", title))
	sb.WriteString(fmt.Sprintf("- Session ID: %s\n", row.ID))
	sb.WriteString(fmt.Sprintf("- 最后交互时间: %s\n", updatedStr))
	sb.WriteString(fmt.Sprintf("- 对话条数: %d\n\n", len(entries)))
	currentLine := 6

	var indexes []userTurnIndex
	for i, entry := range entries {
		seq := i + 1
		roleLabel := "Agent"
		if entry.role == "user" {
			roleLabel = "用户"
			indexes = append(indexes, userTurnIndex{
				seq:     seq,
				line:    currentLine,
				preview: truncateSessionPreview(entry.text, 80),
			})
		}
		block := fmt.Sprintf("## [%d] %s\n%s\n\n", seq, roleLabel, entry.text)
		sb.WriteString(block)
		currentLine += strings.Count(block, "\n")
	}

	formatted := strings.TrimRight(sb.String(), "\n") + "\n"
	limit := p.inlineCharLimit
	if limit <= 0 {
		limit = defaultSessionReadInlineLimit
	}
	charCount := utf8.RuneCountInString(formatted)
	if charCount <= limit {
		return formatted, nil
	}

	tempDir := strings.TrimSpace(p.tempDir)
	if tempDir == "" {
		tempDir = os.TempDir()
	}
	if err := os.MkdirAll(tempDir, 0o755); err != nil {
		return "", fmt.Errorf("创建临时目录失败: %w", err)
	}
	filePath := filepath.Join(tempDir, "devplatform-session-"+sanitizeSessionFilename(row.ID)+".md")
	if err := os.WriteFile(filePath, []byte(formatted), 0o600); err != nil {
		return "", fmt.Errorf("写入临时会话文件失败: %w", err)
	}

	totalLines := strings.Count(formatted, "\n")
	var resp strings.Builder
	resp.WriteString(fmt.Sprintf("会话内容较长（共 %d 条消息，%d 字符，%d 行），已导出至临时文件：\n", len(entries), charCount, totalLines))
	resp.WriteString(fmt.Sprintf("文件路径: %s\n\n", filePath))
	resp.WriteString("请使用文件读取或搜索工具（如分段读取或关键词检索）按需查阅完整内容。\n")
	if len(indexes) > 0 {
		resp.WriteString("用户提问行号索引：\n")
		for _, idx := range indexes {
			resp.WriteString(fmt.Sprintf("- L%d: [%d] 用户: %s\n", idx.line, idx.seq, idx.preview))
		}
	}
	return strings.TrimRight(resp.String(), "\n"), nil
}

func extractDialogueEntries(events []agents.NormalizedEvent) []dialogueEntry {
	out := make([]dialogueEntry, 0, len(events))
	for _, ev := range events {
		if ev.Type != agents.EventMessage || ev.Message == nil {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(ev.Message.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		text := strings.TrimSpace(ev.Message.Text)
		if text == "" {
			continue
		}
		out = append(out, dialogueEntry{role: role, text: text})
	}
	return out
}

func sliceTailTurns(entries []dialogueEntry, tailTurns int) []dialogueEntry {
	if tailTurns <= 0 || len(entries) == 0 {
		return entries
	}
	var turnStarts []int
	for i, e := range entries {
		if e.role == "user" {
			turnStarts = append(turnStarts, i)
		}
	}
	if len(turnStarts) <= tailTurns {
		return entries
	}
	startIdx := turnStarts[len(turnStarts)-tailTurns]
	return entries[startIdx:]
}

func truncateSessionPreview(text string, maxRunes int) string {
	singleLine := strings.Join(strings.Fields(text), " ")
	runes := []rune(singleLine)
	if len(runes) <= maxRunes {
		return singleLine
	}
	return string(runes[:maxRunes]) + "..."
}

func sanitizeSessionFilename(id string) string {
	var sb strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	if sb.Len() == 0 {
		return "unknown"
	}
	return sb.String()
}
