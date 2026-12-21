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

// ToolReadDoc is the MCP tool name exposed to read a knowledge document in full.
const ToolReadDoc = "knowledge_read"

// ToolSuggestEdit is the MCP tool name exposed to submit an edit suggestion for a document.
const ToolSuggestEdit = "knowledge_suggest_edit"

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
		{
			Name:        ToolReadDoc,
			Description: "按知识库 slug 和文档路径一次性读取平台知识库 Markdown 文档的完整内容。当用户消息中出现 <knowledge_doc kb=\"...\" path=\"...\" /> 或需要查阅指定知识库文档时调用。",
			InputSchema: json.RawMessage(`{
				"type": "object",
				"properties": {
					"kb": {"type": "string", "description": "知识库 slug（例如 inbox）"},
					"path": {"type": "string", "description": "文档在知识库内的相对路径（例如 specs/api.md）"}
				},
				"required": ["kb", "path"]
			}`),
			Annotations: &coremcp.ToolAnnotations{
				Title:        "读取知识库文档",
				ReadOnlyHint: boolPtr(true),
			},
		},
		{
			Name:        ToolSuggestEdit,
			Description: "当发现指定知识库文档中的信息有误或需要补充修订时，提交一条修改建议。建议会保存在收集箱（inbox）并关联到目标文档，以评论形式展示在目标文档下方，供人工审核接受或拒绝。",
			InputSchema: json.RawMessage(`{
				"type": "object",
				"properties": {
					"kb": {"type": "string", "description": "目标知识库 slug（例如 inbox、specs）"},
					"path": {"type": "string", "description": "目标文档在知识库内的相对路径（例如 architecture/api.md）"},
					"title": {"type": "string", "description": "修改建议标题 / 问题概要（必填）"},
					"suggestion": {"type": "string", "description": "具体修改建议与依据（Markdown 内容，必填）"},
					"tags": {"type": "array", "items": {"type": "string"}, "description": "可选标签列表"}
				},
				"required": ["kb", "path", "title", "suggestion"]
			}`),
			Annotations: &coremcp.ToolAnnotations{
				Title:           "提交知识库文档修改建议",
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
	switch name {
	case ToolSaveToInbox:
		return p.callSaveToInbox(args, meta)
	case ToolReadDoc:
		return p.callReadDoc(args)
	case ToolSuggestEdit:
		return p.callSuggestEdit(args, meta)
	default:
		return coremcp.TextResult(fmt.Sprintf("未知知识库工具: %s", name), true), nil
	}
}

func (p *MCPProvider) callSaveToInbox(args json.RawMessage, meta coremcp.ExecutionMeta) (coremcp.CallToolResult, error) {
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

func (p *MCPProvider) callReadDoc(args json.RawMessage) (coremcp.CallToolResult, error) {
	var input struct {
		KB   string `json:"kb"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &input); err != nil {
		return coremcp.TextResult(fmt.Sprintf("参数解析失败: %v", err), true), nil
	}
	if strings.TrimSpace(input.KB) == "" || strings.TrimSpace(input.Path) == "" {
		return coremcp.TextResult("kb 与 path 不能为空", true), nil
	}
	doc, err := p.service.ReadDoc(input.KB, input.Path)
	if err != nil {
		return coremcp.TextResult(err.Error(), true), nil
	}
	encoded, _ := json.Marshal(doc)
	return coremcp.TextResult(string(encoded), false), nil
}

func (p *MCPProvider) callSuggestEdit(args json.RawMessage, meta coremcp.ExecutionMeta) (coremcp.CallToolResult, error) {
	var input struct {
		KB         string   `json:"kb"`
		Path       string   `json:"path"`
		Title      string   `json:"title"`
		Suggestion string   `json:"suggestion"`
		Tags       []string `json:"tags"`
	}
	if err := json.Unmarshal(args, &input); err != nil {
		return coremcp.TextResult(fmt.Sprintf("参数解析失败: %v", err), true), nil
	}
	source := strings.TrimSpace(meta.SessionID)
	if source == "" {
		source = strings.TrimSpace(meta.Source)
	}
	res, err := p.service.SuggestEdit(SuggestEditInput{
		KB:            input.KB,
		Path:          input.Path,
		Title:         input.Title,
		Suggestion:    input.Suggestion,
		Tags:          input.Tags,
		SourceSession: source,
	})
	if err != nil {
		return coremcp.TextResult(err.Error(), true), nil
	}
	encoded, _ := json.Marshal(res)
	return coremcp.TextResult(string(encoded), false), nil
}
