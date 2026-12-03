package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	coremcp "devplatform/internal/core/mcp"
)

// BuiltinProviderSlug is the stable identifier for the built-in memory MCP module.
const BuiltinProviderSlug = "memory"

// Tool names exposed by the built-in memory MCP provider.
const (
	ToolMemorySearch = "memory_search"
	ToolMemoryGet    = "memory_get"
	ToolMemorySave   = "memory_save"
	ToolMemoryUpdate = "memory_update"
	ToolMemoryDelete = "memory_delete"
)

// MCPProvider exposes the memory service as a coremcp.ToolProvider.
type MCPProvider struct {
	service *Service
}

// NewMCPProvider constructs an MCP ToolProvider backed by service.
func NewMCPProvider(service *Service) *MCPProvider {
	return &MCPProvider{service: service}
}

var _ coremcp.ToolProvider = (*MCPProvider)(nil)

func boolPtr(v bool) *bool { return &v }

// ListTools returns the built-in memory MCP tool definitions.
func (p *MCPProvider) ListTools(ctx context.Context) ([]coremcp.Tool, error) {
	return []coremcp.Tool{
		{
			Name:        ToolMemorySearch,
			Description: "检索平台长期记忆（支持全局偏好与项目经验混合召回）。遇到跨会话偏好、历史架构决策、常见踩坑时优先检索。",
			InputSchema: json.RawMessage(`{
				"type": "object",
				"properties": {
					"query": {"type": "string", "description": "检索关键词或自然语言问题描述"},
					"scope": {"type": "string", "enum": ["all", "global", "project"], "description": "记忆作用域，默认 all（同时检索全局与当前项目）"},
					"project_id": {"type": "integer", "description": "可选：指定项目 ID"},
					"workspace_path": {"type": "string", "description": "可选：当前项目工作目录路径，用于自动定位所属项目记忆"},
					"category": {"type": "string", "enum": ["preference", "fact", "decision", "experience"], "description": "可选：按分类过滤"},
					"limit": {"type": "integer", "description": "返回条数上限，默认 5，最大 20"}
				},
				"required": ["query"]
			}`),
			Annotations: &coremcp.ToolAnnotations{
				Title:        "检索记忆",
				ReadOnlyHint: boolPtr(true),
			},
		},
		{
			Name:        ToolMemoryGet,
			Description: "按记忆 ID 读取单条记忆的完整正文与元数据，并记录命中次数。",
			InputSchema: json.RawMessage(`{
				"type": "object",
				"properties": {
					"id": {"type": "integer", "description": "记忆条目 ID"}
				},
				"required": ["id"]
			}`),
			Annotations: &coremcp.ToolAnnotations{
				Title:        "读取记忆详情",
				ReadOnlyHint: boolPtr(true),
			},
		},
		{
			Name:        ToolMemorySave,
			Description: "保存一条值得跨会话长期保留的记忆（如用户明确偏好、项目架构约定、重要决策或踩坑经验）。请勿保存密钥或临时一次性日志。",
			InputSchema: json.RawMessage(`{
				"type": "object",
				"properties": {
					"scope": {"type": "string", "enum": ["global", "project"], "description": "global=跨项目通用偏好；project=绑定当前项目（未传时若上下文含项目则默认 project）"},
					"project_id": {"type": "integer", "description": "可选：项目 ID"},
					"workspace_path": {"type": "string", "description": "可选：当前工作目录路径"},
					"category": {"type": "string", "enum": ["preference", "fact", "decision", "experience"], "description": "记忆分类"},
					"title": {"type": "string", "description": "简明摘要标题"},
					"content": {"type": "string", "description": "完整记忆正文"},
					"tags": {"type": "array", "items": {"type": "string"}, "description": "可选标签列表"},
					"importance": {"type": "integer", "description": "重要度 1~5，默认 3"},
					"dedup_key": {"type": "string", "description": "可选去重键；同作用域下同键存在时幂等更新"}
				},
				"required": ["content"]
			}`),
			Annotations: &coremcp.ToolAnnotations{
				Title:           "保存记忆",
				ReadOnlyHint:    boolPtr(false),
				DestructiveHint: boolPtr(false),
			},
		},
		{
			Name:        ToolMemoryUpdate,
			Description: "更新已有记忆的内容、标题、标签或重要度。",
			InputSchema: json.RawMessage(`{
				"type": "object",
				"properties": {
					"id": {"type": "integer", "description": "记忆 ID"},
					"title": {"type": "string"},
					"content": {"type": "string"},
					"category": {"type": "string", "enum": ["preference", "fact", "decision", "experience"]},
					"tags": {"type": "array", "items": {"type": "string"}},
					"importance": {"type": "integer"}
				},
				"required": ["id"]
			}`),
			Annotations: &coremcp.ToolAnnotations{
				Title:           "更新记忆",
				ReadOnlyHint:    boolPtr(false),
				DestructiveHint: boolPtr(false),
			},
		},
		{
			Name:        ToolMemoryDelete,
			Description: "删除一条已过时或错误的记忆条目。",
			InputSchema: json.RawMessage(`{
				"type": "object",
				"properties": {
					"id": {"type": "integer", "description": "记忆 ID"}
				},
				"required": ["id"]
			}`),
			Annotations: &coremcp.ToolAnnotations{
				Title:           "删除记忆",
				ReadOnlyHint:    boolPtr(false),
				DestructiveHint: boolPtr(true),
			},
		},
	}, nil
}

// CallTool executes one built-in memory tool.
func (p *MCPProvider) CallTool(ctx context.Context, name string, args json.RawMessage, meta coremcp.ExecutionMeta) (coremcp.CallToolResult, error) {
	if p.service == nil {
		return coremcp.TextResult("记忆服务未就绪", true), nil
	}
	policy, err := p.service.GetPolicy()
	if err == nil && !policy.Enabled {
		return coremcp.TextResult("平台记忆功能已在全局设置中禁用", true), nil
	}

	switch name {
	case ToolMemorySearch:
		var in struct {
			Query         string  `json:"query"`
			Scope         string  `json:"scope"`
			ProjectID     uint    `json:"project_id"`
			WorkspacePath string  `json:"workspace_path"`
			Category      string  `json:"category"`
			Limit         int     `json:"limit"`
			MinScore      float64 `json:"min_score"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return coremcp.TextResult("参数解析失败: "+err.Error(), true), nil
		}
		if in.ProjectID == 0 {
			in.ProjectID = meta.ProjectID
		}
		results, err := p.service.Search(ctx, SearchQuery{
			Query:         in.Query,
			Scope:         in.Scope,
			ProjectID:     in.ProjectID,
			WorkspacePath: in.WorkspacePath,
			Category:      in.Category,
			Limit:         in.Limit,
			MinScore:      in.MinScore,
		})
		if err != nil {
			return coremcp.TextResult(err.Error(), true), nil
		}
		raw, _ := json.MarshalIndent(map[string]any{
			"count":   len(results),
			"results": results,
		}, "", "  ")
		return coremcp.TextResult(string(raw), false), nil

	case ToolMemoryGet:
		var in struct {
			ID uint `json:"id"`
		}
		if err := json.Unmarshal(args, &in); err != nil || in.ID == 0 {
			return coremcp.TextResult("请提供有效的记忆 id", true), nil
		}
		item, err := p.service.Get(in.ID)
		if err != nil {
			return coremcp.TextResult(err.Error(), true), nil
		}
		p.service.repo.RecordHits([]uint{item.ID}, p.service.now())
		raw, _ := json.MarshalIndent(item, "", "  ")
		return coremcp.TextResult(string(raw), false), nil

	case ToolMemorySave:
		var in struct {
			Scope         string   `json:"scope"`
			ProjectID     uint     `json:"project_id"`
			WorkspacePath string   `json:"workspace_path"`
			Category      string   `json:"category"`
			Title         string   `json:"title"`
			Content       string   `json:"content"`
			Tags          []string `json:"tags"`
			Importance    int      `json:"importance"`
			DedupKey      string   `json:"dedup_key"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return coremcp.TextResult("参数解析失败: "+err.Error(), true), nil
		}
		if in.ProjectID == 0 {
			in.ProjectID = meta.ProjectID
		}
		created, err := p.service.Create(ctx, CreateInput{
			Scope:           in.Scope,
			ProjectID:       in.ProjectID,
			WorkspacePath:   in.WorkspacePath,
			Category:        in.Category,
			Title:           in.Title,
			Content:         in.Content,
			Tags:            in.Tags,
			Importance:      in.Importance,
			Source:          SourceAgent,
			SourceSessionID: meta.SessionID,
			DedupKey:        in.DedupKey,
		})
		if err != nil {
			return coremcp.TextResult(err.Error(), true), nil
		}
		raw, _ := json.MarshalIndent(created, "", "  ")
		return coremcp.TextResult(string(raw), false), nil

	case ToolMemoryUpdate:
		var in struct {
			ID         uint     `json:"id"`
			Title      *string  `json:"title"`
			Content    *string  `json:"content"`
			Category   *string  `json:"category"`
			Tags       []string `json:"tags"`
			Importance *int     `json:"importance"`
		}
		if err := json.Unmarshal(args, &in); err != nil || in.ID == 0 {
			return coremcp.TextResult("请提供有效的记忆 id", true), nil
		}
		updated, err := p.service.Update(ctx, in.ID, UpdateInput{
			Category:   in.Category,
			Title:      in.Title,
			Content:    in.Content,
			Tags:       in.Tags,
			HasTags:    in.Tags != nil,
			Importance: in.Importance,
		})
		if err != nil {
			return coremcp.TextResult(err.Error(), true), nil
		}
		raw, _ := json.MarshalIndent(updated, "", "  ")
		return coremcp.TextResult(string(raw), false), nil

	case ToolMemoryDelete:
		var in struct {
			ID uint `json:"id"`
		}
		if err := json.Unmarshal(args, &in); err != nil || in.ID == 0 {
			return coremcp.TextResult("请提供有效的记忆 id", true), nil
		}
		if err := p.service.Delete(in.ID); err != nil {
			return coremcp.TextResult(err.Error(), true), nil
		}
		return coremcp.TextResult(fmt.Sprintf(`{"deleted":true,"id":%d}`, in.ID), false), nil

	default:
		return coremcp.TextResult("unknown memory tool: "+strings.TrimSpace(name), true), nil
	}
}
