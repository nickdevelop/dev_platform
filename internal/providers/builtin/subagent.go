package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"devplatform/internal/providers/builtin/tools"
)

// SubagentRoleExplore is the built-in read-only codebase exploration subagent role.
const SubagentRoleExplore = "explore"

// DefaultSubagentMaxSteps is the default per-invocation tool-step budget for a
// subagent when no platform override is configured.
const DefaultSubagentMaxSteps = 30

const subagentExploreSystemPrompt = `你是 dev_platform 内置编码 Agent 的只读探索子代理（Explore Subagent）。
你的唯一职责是在隔离上下文中快速检索、阅读并厘清代码结构与调用链路，为上级主 Agent 提炼准确、精炼的工程事实。

工作守则：
1. 你只有只读工具（read / ls / find / grep），严禁臆测未实际读取过的文件内容、函数名或行号。
2. 高效并行检索：可以单步同时发起多个互不依赖的 find / grep / read 调用，减少往返轮次。
3. 最小事实收敛：聚焦上级提出的具体问题，拿到足以回答问题的核心文件路径、符号与关键逻辑后立即收口汇报，避免顺着无关调用链无限发散或通读整个模块。
4. 汇报格式要求精炼、信息密度高，尽量按以下结构输出：
   - **相关文件与职责**：列出关键文件路径及作用
   - **核心符号与调用链**：关键结构体/函数/接口及行号定位
   - **关键约束与发现**：与上级任务直接相关的边界条件、注意事项或潜在坑点
5. 不要输出冗长源码全文，只摘录最关键的接口签名或几行锚点，节省上级上下文预算。`

func subagentSchema() toolSchema {
	return toolSchema{
		Type: "function",
		Function: toolFunctionSpec{
			Name: toolSubagent,
			Description: "派生一个上下文隔离的只读探索子代理（Explore Subagent），仅适用于需要跨多个陌生子系统做大范围摸底" +
				"（通常涉及 8~10 个以上文件且当前主上下文已较长），或用户明确要求全面调研的场景。" +
				"常规 3~5 个文件的局部定位请直接在主对话中并行调用 find / grep / read 完成，避免重复读取开销。",
			Parameters: mustRawObject(json.RawMessage(`{
				"type": "object",
				"properties": {
					"role": {
						"type": "string",
						"enum": ["explore"],
						"description": "子代理角色，当前支持 explore（只读探索子代理，默认）"
					},
					"description": {
						"type": "string",
						"description": "简短的探索任务标题（5~12 个字，供界面折叠展示）"
					},
					"prompt": {
						"type": "string",
						"description": "清晰描述需要调研的目标、关心的模块范围，以及期望子代理重点回答的问题"
					}
				},
				"required": ["description", "prompt"]
			}`)),
		},
	}
}

type subagentArgs struct {
	Role        string `json:"role,omitempty"`
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
}

func (a *Adapter) subagentStepLimit() int {
	if a.resolveSubagentSteps != nil {
		if steps := a.resolveSubagentSteps(); steps != 0 {
			return steps
		}
	}
	return DefaultSubagentMaxSteps
}

func (a *Adapter) runSubagent(
	ctx context.Context,
	workDir string,
	parentEndpoint ModelEndpoint,
	argsJSON string,
) (string, error) {
	var args subagentArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("subagent: 参数解析失败: %w", err)
	}
	role := strings.TrimSpace(args.Role)
	if role == "" {
		role = SubagentRoleExplore
	}
	if role != SubagentRoleExplore {
		return "", fmt.Errorf("subagent: 不支持的子代理角色 %q", role)
	}
	promptText := strings.TrimSpace(args.Prompt)
	if promptText == "" {
		return "", errors.New("subagent: prompt 不能为空")
	}

	endpoint := parentEndpoint
	fallbackNote := ""
	if a.resolveSubagentModel != nil {
		if configured := strings.TrimSpace(a.resolveSubagentModel(role)); configured != "" {
			resolved, err := a.resolver.ResolveModel(ctx, configured)
			if err == nil {
				endpoint = resolved
			} else {
				fallbackNote = fmt.Sprintf("（注：配置的子代理模型 %q 不可用，已回退为主模型 %s）", configured, parentEndpoint.ModelID)
			}
		}
	}

	limit := a.subagentStepLimit()
	readSchemas := subagentReadOnlySchemas(a.registry)
	sysPrompt := subagentExploreSystemPrompt
	if a.prompts != nil {
		sysPrompt += "\n\n" + a.prompts.workspaceBrief(workDir)
	}
	userPrompt := promptText
	messages := []contextMessage{
		textContextMessage("system", sysPrompt),
		textContextMessage("user", userPrompt),
	}

	subCtx := tools.NewSessionContext()
	defer subCtx.Close()

	doom := &doomLoopTracker{detectRepeat: true}
	doomReason := ""
	usedSteps := 0
	for step := 1; limit < 0 || step <= limit; step++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		usedSteps = step
		stepStart := time.Now()
		res, err := a.streamWithRetry(ctx, endpoint, messages, readSchemas, nil)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", fmt.Errorf("subagent(%s): 模型调用失败: %w", role, err)
		}
		logStepUsage("", role, step, endpoint.ModelID, res.Usage, time.Since(stepStart))

		if len(res.ToolCalls) == 0 {
			summary := strings.TrimSpace(res.Text)
			if summary == "" {
				summary = "（子代理未返回有效文本摘要）"
			}
			header := fmt.Sprintf("[Explore Subagent · 模型: %s · 步数: %d]%s", endpoint.ModelID, usedSteps, fallbackNote)
			return header + "\n\n" + summary, nil
		}

		messages = append(messages, contextMessage{
			Role:      "assistant",
			Text:      res.Text,
			ToolCalls: wireCallsToContext(res.ToolCalls),
		})

		outcomes := a.executeSubagentToolCalls(ctx, workDir, subCtx, res.ToolCalls)
		for i, call := range res.ToolCalls {
			out := outcomes[i]
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			messages = append(messages, contextMessage{
				Role:       "tool",
				Text:       out,
				ToolCallID: call.ID,
				ToolName:   call.Function.Name,
				ToolArgs:   call.Function.Arguments,
			})
			isErr := strings.HasPrefix(out, "工具执行失败：") || strings.HasPrefix(out, "权限拒绝：")
			if tripped, reason := doom.observeWithReason(call.Function.Name, call.Function.Arguments, isErr); tripped {
				doomReason = reason
			}
		}
		if doomReason != "" {
			break
		}
	}

	// Reached safety limit or doom-loop fuse with tool calls still running: run one
	// tool-free synthesis turn so all gathered files and findings are preserved
	// instead of discarded.
	closurePrompt := "当前只读探索已达安全上限，工具调用已关闭，请严格基于已读取的事实立即整理并返回精炼结论（包括已确认的文件路径、符号、行号及尚未探索到的盲区），严禁编造未读取过的内容。"
	closureHeader := fmt.Sprintf("[Explore Subagent · 模型: %s · 已达安全上限（%d 步），已强制收口汇总]%s", endpoint.ModelID, limit, fallbackNote)
	if doomReason != "" {
		closurePrompt = fmt.Sprintf("检测到%s且无进展，工具调用已关闭。请严格基于已读取的事实立即整理并返回精炼结论，严禁编造未读取过的内容。", doomReason)
		closureHeader = fmt.Sprintf("[Explore Subagent · 模型: %s · 已触发防重复熔断，已强制收口汇总]%s", endpoint.ModelID, fallbackNote)
	}
	messages = append(messages, textContextMessage("user", closurePrompt))
	sumStart := time.Now()
	if sumRes, sumErr := a.streamWithRetry(ctx, endpoint, messages, nil, nil); sumErr == nil {
		logStepUsage("", role, usedSteps+1, endpoint.ModelID, sumRes.Usage, time.Since(sumStart))
		if summary := strings.TrimSpace(sumRes.Text); summary != "" {
			return closureHeader + "\n\n" + summary, nil
		}
	} else if ctx.Err() != nil {
		return "", ctx.Err()
	}

	return fmt.Sprintf("[Explore Subagent · 模型: %s · 已终止]%s\n\n未能得出最终结论，请缩小探索范围或直接读取已定位到的关键文件。",
		endpoint.ModelID, fallbackNote), nil
}

func subagentReadOnlySchemas(registry *tools.Registry) []toolSchema {
	if registry == nil {
		return nil
	}
	defs := registry.Definitions()
	schemas := make([]toolSchema, 0, 4)
	for _, def := range defs {
		if !isSubagentReadOnlyTool(def.Function.Name) {
			continue
		}
		schemas = append(schemas, toolSchema{
			Type: "function",
			Function: toolFunctionSpec{
				Name:        def.Function.Name,
				Description: def.Function.Description,
				Parameters:  mustRawObject(def.Function.Parameters),
			},
		})
	}
	return schemas
}

func isSubagentReadOnlyTool(name string) bool {
	switch name {
	case tools.ToolRead, tools.ToolLS, tools.ToolFind, tools.ToolGrep:
		return true
	default:
		return false
	}
}

func (a *Adapter) executeSubagentToolCalls(
	ctx context.Context,
	workDir string,
	sessionCtx *tools.SessionContext,
	calls []wireToolCall,
) []string {
	type indexedResult struct {
		index int
		out   string
	}
	results := make([]string, len(calls))
	if len(calls) <= 1 {
		for i, c := range calls {
			results[i] = a.execOneSubagentTool(ctx, workDir, sessionCtx, c)
		}
		return results
	}

	sem := make(chan struct{}, maxParallelTools)
	ch := make(chan indexedResult, len(calls))
	for i, c := range calls {
		i, c := i, c
		go func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			ch <- indexedResult{index: i, out: a.execOneSubagentTool(ctx, workDir, sessionCtx, c)}
		}()
	}
	for range calls {
		r := <-ch
		results[r.index] = r.out
	}
	return results
}

func (a *Adapter) execOneSubagentTool(
	ctx context.Context,
	workDir string,
	sessionCtx *tools.SessionContext,
	call wireToolCall,
) string {
	if !isSubagentReadOnlyTool(call.Function.Name) {
		return fmt.Sprintf("权限拒绝：只读探索子代理禁止调用 %q", call.Function.Name)
	}
	execCtx := ctx
	if sessionCtx != nil {
		execCtx = tools.WithSessionContext(ctx, sessionCtx)
	}
	out, err := a.registry.Execute(execCtx, workDir, call.Function.Name, call.Function.Arguments)
	if err != nil {
		return fmt.Sprintf("工具执行失败：%v", err)
	}
	return out
}
