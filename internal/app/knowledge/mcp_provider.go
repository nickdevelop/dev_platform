package knowledge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	coremcp "devplatform/internal/core/mcp"
)

// ToolSaveToInbox is the MCP tool name exposed to save reports into inbox/.
const ToolSaveToInbox = "knowledge_save_to_inbox"

// MCPProvider exposes knowledge inbox writing as a coremcp.ToolProvider.
type MCPProvider struct {
	service *Service
}

// NewMCPProvider constructs an MCP ToolProvider backed by service.
func NewMCPProvider(service *Service) *MCPProvider {
	return &MCPProvider{service: service}
}

var _ coremcp.ToolProvider = (*MCPProvider)(nil)

func boolPtr(v bool) *bool { return &v }

// ListTools returns the built-in knowledge MCP tool definitions.
func (p *MCPProvider) ListTools(_ context.Context) ([]coremcp.Tool, error) {
	return []coremcp.Tool{
		{
			Name:        ToolSaveToInbox,
			Description: "将结论、排查报告或总结以 Markdown 文件形式保存到平台知识库收集箱（inbox）。仅当用户明确指令将内容保存到知识库时调用，禁止自主触发。",
			InputSchema: json.RawMessage(`{
				"type": "object",
				"properties": {
					"title": {"type": "string", "description": "文档标题（必填）"},
					"content": {"type": "string", "description": "Markdown 正文内容（必填）"},
					"tags": {"type": "array", "items": {"type": "string"}, "description": "可选标签列表"},
					"filename": {"type": "string", "description": "可选文件名（不含路径，默认按 YYYY-MM-DD-<slug>.md 生成）"}
				},
				"required": ["title", "content"]
			}`),
			Annotations: &coremcp.ToolAnnotations{
				Title:           "保存到知识库收集箱",
				ReadOnlyHint:    boolPtr(false),
				DestructiveHint: boolPtr(false),
			},
		},
	}, nil
}

// CallTool executes one built-in knowledge MCP tool.
func (p *MCPProvider) CallTool(_ context.Context, name string, args json.RawMessage, meta coremcp.ExecutionMeta) (coremcp.CallToolResult, error) {
	if p.service == nil {
		return coremcp.TextResult("知识库服务未就绪", true), nil
	}
	if name != ToolSaveToInbox {
		return coremcp.TextResult(fmt.Sprintf("未知知识库工具: %s", name), true), nil
	}

	var input struct {
		Title    string   `json:"title"`
		Content  string   `json:"content"`
		Tags     []string `json:"tags"`
		Filename string   `json:"filename"`
	}
	if err := json.Unmarshal(args, &input); err != nil {
		return coremcp.TextResult(fmt.Sprintf("参数解析失败: %v", err), true), nil
	}

	source := strings.TrimSpace(meta.SessionID)
	if source == "" {
		source = strings.TrimSpace(meta.Source)
	}
	res, err := p.service.SaveToInbox(SaveToInboxInput{
		Title:         input.Title,
		Content:       input.Content,
		Tags:          input.Tags,
		Filename:      input.Filename,
		SourceSession: source,
	})
	if err != nil {
		return coremcp.TextResult(err.Error(), true), nil
	}
	encoded, _ := json.Marshal(res)
	return coremcp.TextResult(string(encoded), false), nil
}
