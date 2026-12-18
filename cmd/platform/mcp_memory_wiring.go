package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"devplatform/internal/app/chat"
	"devplatform/internal/app/knowledge"
	"devplatform/internal/app/mcp"
	"devplatform/internal/app/memory"
	"devplatform/internal/app/projects"
	"devplatform/internal/app/settings"
	coremcp "devplatform/internal/core/mcp"
	"devplatform/internal/providers/builtin"
)

// projectPathResolver adapts projects.Service onto memory.ProjectResolver.
type projectPathResolver struct {
	projects *projects.Service
}

func (r projectPathResolver) ResolveProjectByPath(path string) (uint, string, bool) {
	if r.projects == nil || strings.TrimSpace(path) == "" {
		return 0, "", false
	}
	cleanTarget := filepath.Clean(path)
	list, err := r.projects.List()
	if err != nil {
		return 0, "", false
	}
	var bestID uint
	var bestName string
	bestLen := -1
	for _, p := range list {
		cleanProj := filepath.Clean(p.Path)
		if cleanTarget == cleanProj || strings.HasPrefix(cleanTarget, cleanProj+string(filepath.Separator)) {
			if len(cleanProj) > bestLen {
				bestID = p.ID
				bestName = p.Name
				bestLen = len(cleanProj)
			}
		}
	}
	if bestID == 0 {
		return 0, "", false
	}
	return bestID, bestName, true
}

func (r projectPathResolver) ProjectName(projectID uint) string {
	if r.projects == nil || projectID == 0 {
		return ""
	}
	p, err := r.projects.Get(projectID)
	if err != nil {
		return ""
	}
	return p.Name
}

// builtinMCPTools adapts mcp.Service onto builtin.ExternalToolProvider.
type builtinMCPTools struct {
	mcp      *mcp.Service
	projects projectPathResolver
}

func (b *builtinMCPTools) ListTools(ctx context.Context) ([]builtin.ExternalToolDef, error) {
	if b.mcp == nil {
		return nil, nil
	}
	list := b.mcp.ListExecutableTools(ctx, nil, true)
	out := make([]builtin.ExternalToolDef, 0, len(list))
	for _, t := range list {
		out = append(out, builtin.ExternalToolDef{
			Name:            t.Name,
			Description:     t.Description,
			Parameters:      t.Parameters,
			RequireApproval: t.Kind == mcp.KindExternal,
		})
	}
	return out, nil
}

func (b *builtinMCPTools) CallTool(ctx context.Context, directory, sessionID, name, argsJSON string) (string, error) {
	if b.mcp == nil {
		return "", fmt.Errorf("mcp service not ready")
	}
	projectID, _, _ := b.projects.ResolveProjectByPath(directory)
	out, _, err := b.mcp.ExecuteTool(ctx, name, argsJSON, coremcp.ExecutionMeta{
		ProjectID: projectID,
		SessionID: sessionID,
		Source:    "embedded_agent",
	})
	return out, err
}

// builtinMemoryHook adapts memory.Service onto builtin.TurnMemoryHook.
type builtinMemoryHook struct {
	memory *memory.Service
}

func (h *builtinMemoryHook) RecallContext(ctx context.Context, directory, query string) (string, error) {
	if h.memory == nil {
		return "", nil
	}
	block, _, err := h.memory.RecallForPrompt(ctx, 0, directory, query)
	return block, err
}

func (h *builtinMemoryHook) OnTurnCompleted(directory, sessionID, userText, assistantText string) {
	if h.memory == nil {
		return
	}
	h.memory.EnqueueExtract(memory.ExtractRequest{
		WorkspacePath: directory,
		SessionID:     sessionID,
		UserText:      userText,
		AssistantText: assistantText,
		SourceLabel:   "embedded_agent",
	})
}

// builtinPluginProvider adapts settings.Service onto builtin.PluginProvider.
type builtinPluginProvider struct {
	settings *settings.Service
}

func (p *builtinPluginProvider) ListEnabledPlugins(ctx context.Context) ([]builtin.CoderPlugin, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.settings == nil {
		return nil, nil
	}
	items, err := p.settings.EnabledCoderPlugins()
	if err != nil {
		return nil, err
	}
	out := make([]builtin.CoderPlugin, 0, len(items))
	for _, item := range items {
		out = append(out, builtin.CoderPlugin{
			ID:                item.ID,
			Name:              item.Name,
			Description:       item.Description,
			Enabled:           item.Enabled,
			BeforeUserMessage: toBuiltinPluginAction(item.BeforeUserMessage),
			BeforeToolCall:    toBuiltinPluginAction(item.BeforeToolCall),
			AfterToolCall:     toBuiltinPluginAction(item.AfterToolCall),
			BeforeTurnEnd:     toBuiltinPluginAction(item.BeforeTurnEnd),
			BeforeCompact:     toBuiltinPluginAction(item.BeforeCompact),
		})
	}
	return out, nil
}

func toBuiltinPluginAction(a *settings.CoderPluginHookAction) *builtin.PluginHookAction {
	if a == nil {
		return nil
	}
	return &builtin.PluginHookAction{
		Mode:       a.Mode,
		Prompt:     a.Prompt,
		ToolNames:  a.ToolNames,
		ScriptLang: a.ScriptLang,
		ScriptCode: a.ScriptCode,
	}
}

// chatScopedToolBuilder merges platformtools and selected MCP tools per ChatGroup/BotChannel.
type chatScopedToolBuilder struct {
	mcp *mcp.Service
}

func (b *chatScopedToolBuilder) BuildExecutor(ctx context.Context, scope chat.ToolScope, base chat.ToolExecutor) chat.ToolExecutor {
	var baseDefs []chat.ToolDefinition
	if scope.EnablePlatformTools && base != nil {
		baseDefs = base.Definitions()
	}

	var mcpTools []mcp.ExecutableTool
	if scope.EnableMCP && b.mcp != nil && len(scope.EnabledMCPServers) > 0 {
		mcpTools = b.mcp.ListExecutableTools(ctx, scope.EnabledMCPServers, false)
	}

	if len(baseDefs) == 0 && len(mcpTools) == 0 {
		return nil
	}

	defs := make([]chat.ToolDefinition, 0, len(baseDefs)+len(mcpTools))
	baseNames := make(map[string]bool, len(baseDefs))
	for _, d := range baseDefs {
		baseNames[d.Function.Name] = true
		defs = append(defs, d)
	}
	mcpNames := make(map[string]bool, len(mcpTools))
	for _, t := range mcpTools {
		if baseNames[t.Name] || mcpNames[t.Name] {
			continue
		}
		mcpNames[t.Name] = true
		params := t.Parameters
		if len(params) == 0 {
			params = json.RawMessage(`{"type":"object"}`)
		}
		defs = append(defs, chat.ToolDefinition{
			Type: "function",
			Function: chat.FunctionSchema{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  params,
			},
		})
	}
	return &compositeChatExecutor{
		defs:     defs,
		base:     base,
		baseSet:  baseNames,
		mcp:      b.mcp,
		mcpNames: mcpNames,
	}
}

type compositeChatExecutor struct {
	defs     []chat.ToolDefinition
	base     chat.ToolExecutor
	baseSet  map[string]bool
	mcp      *mcp.Service
	mcpNames map[string]bool
}

func (e *compositeChatExecutor) Definitions() []chat.ToolDefinition {
	return e.defs
}

func (e *compositeChatExecutor) Execute(ctx context.Context, name string, argsJSON string) (string, error) {
	if e.base != nil && e.baseSet[name] {
		return e.base.Execute(ctx, name, argsJSON)
	}
	if e.mcp != nil && e.mcpNames[name] {
		out, _, err := e.mcp.ExecuteTool(ctx, name, argsJSON, coremcp.ExecutionMeta{
			Source: "chat_assistant",
		})
		return out, err
	}
	return "", fmt.Errorf("tool %q is not enabled for this assistant", name)
}

// chatMemoryHook adapts memory.Service onto chat.TurnMemoryHook.
type chatMemoryHook struct {
	memory *memory.Service
}

func (h *chatMemoryHook) RecallContext(ctx context.Context, query string) (string, error) {
	if h.memory == nil {
		return "", nil
	}
	block, _, err := h.memory.RecallForPrompt(ctx, 0, "", query)
	return block, err
}

func (h *chatMemoryHook) OnTurnCompleted(chatID uint, userText, assistantText string) {
	if h.memory == nil {
		return
	}
	h.memory.EnqueueExtract(memory.ExtractRequest{
		SessionID:     fmt.Sprintf("chat-%d", chatID),
		UserText:      userText,
		AssistantText: assistantText,
		SourceLabel:   "chat_assistant",
	})
}

type chatKnowledgeReader struct {
	knowledge *knowledge.Service
}

func (r *chatKnowledgeReader) ReadDocContent(kbSlug, docPath string) (string, string, error) {
	if r.knowledge == nil {
		return "", "", fmt.Errorf("knowledge service unavailable")
	}
	doc, err := r.knowledge.ReadDoc(kbSlug, docPath)
	if err != nil {
		return "", "", err
	}
	return doc.Name, doc.Content, nil
}

// seedMemorySkill writes a built-in /memory skill guide into dataDir/skills/memory/SKILL.md
// when absent. Only the embedded agent consumes this tier: it lists the skill in
// its system prompt (name, description and file location) and reads the body on
// demand. External agent backends never scan <dataDir>/skills, and the session
// slash-command discovery deliberately omits this tier, so the guide is not
// advertised to them as a command they cannot resolve.
func seedMemorySkill(dataDir string) {
	if strings.TrimSpace(dataDir) == "" {
		return
	}
	skillPath := filepath.Join(dataDir, "skills", "memory", "SKILL.md")
	if _, err := os.Stat(skillPath); err == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(skillPath), 0o755); err != nil {
		return
	}
	content := `---
name: memory
description: 检索与沉淀跨会话长期记忆（全局个人偏好、项目架构约定与踩坑经验）
---

# 智能体长期记忆使用规范

当平台挂载了记忆工具（memory_search / memory_get / memory_save / memory_update / memory_delete）时，请遵循以下实践：

1. **按需召回**：在开始复杂需求、遇到历史约定或用户提及“之前/偏好/规范”时，先调用 ` + "`memory_search`" + `（建议传入当前工作目录 ` + "`workspace_path`" + `）检索相关全局与项目记忆。
2. **精简读取**：若搜索结果摘要不足，调用 ` + "`memory_get`" + ` 读取完整正文。
3. **高质量保存**：当发现用户明确偏好、工程关键架构决策、非显而易见的排障踩坑结论时，调用 ` + "`memory_save`" + ` 沉淀为长期记忆（避免保存临时日志或敏感密钥）。
4. **作用域区分**：通用习惯用 ` + "`scope=\"global\"`" + `，特定项目规范与上下文用 ` + "`scope=\"project\"`" + ` 并提供 ` + "`workspace_path`" + `。
`
	_ = os.WriteFile(skillPath, []byte(content), 0o644)
}
