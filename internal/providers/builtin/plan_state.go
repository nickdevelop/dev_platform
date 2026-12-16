package builtin

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	toolTodoWrite = "todo_write"
)

// TodoStatus values match common agent checklist lifecycles.
const (
	TodoPending    = "pending"
	TodoInProgress = "in_progress"
	TodoCompleted  = "completed"
	TodoCancelled  = "cancelled"
)

// todoItem describes one tracked work item in the session's working plan.
type todoItem struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	Status  string `json:"status"`
}

// planState holds the session's pinned requirements/constraints and checklist.
// It is injected near the tail of each LLM request so long explorations never
// cause the model to forget earlier confirmed requirements.
type planState struct {
	Constraints []string   `json:"constraints,omitempty"`
	PlanSummary string     `json:"planSummary,omitempty"`
	Todos       []todoItem `json:"todos,omitempty"`
	UpdatedAt   time.Time  `json:"updatedAt,omitempty"`
}

func (p *planState) empty() bool {
	if p == nil {
		return true
	}
	return len(p.Constraints) == 0 && strings.TrimSpace(p.PlanSummary) == "" && len(p.Todos) == 0
}

func (p *planState) clone() *planState {
	if p == nil {
		return nil
	}
	cp := &planState{
		PlanSummary: p.PlanSummary,
		UpdatedAt:   p.UpdatedAt,
	}
	if len(p.Constraints) > 0 {
		cp.Constraints = append([]string(nil), p.Constraints...)
	}
	if len(p.Todos) > 0 {
		cp.Todos = append([]todoItem(nil), p.Todos...)
	}
	return cp
}

func todoWriteSchema() toolSchema {
	return toolSchema{
		Type: "function",
		Function: toolFunctionSpec{
			Name: toolTodoWrite,
			Description: "记录并更新当前任务的「已确认约束条件」与「结构化步骤清单（Todo）」。" +
				"常规 3~5 步以内的局部改动或简单问答不要调用此工具；仅在跨多文件、多阶段或约束条件容易遗漏的复杂任务中按需启用。",
			Parameters: mustRawObject(json.RawMessage(`{
				"type": "object",
				"properties": {
					"constraints": {
						"type": "array",
						"description": "用户已确认的关键约束或硬边界（传入则整体更新当前约束列表，省略则保留现有约束）",
						"items": { "type": "string" }
					},
					"plan_summary": {
						"type": "string",
						"description": "当前实施主方案的简要说明（传入则更新，省略则保留现有说明）"
					},
					"todos": {
						"type": "array",
						"description": "完整的工作步骤清单（全量覆盖当前清单；传入空数组 [] 可清空当前清单）",
						"items": {
							"type": "object",
							"properties": {
								"id": { "type": "string", "description": "步骤编号或短标识，如 step-1" },
								"content": { "type": "string", "description": "该步骤要完成的具体事项" },
								"status": {
									"type": "string",
									"enum": ["pending", "in_progress", "completed", "cancelled"],
									"description": "当前状态"
								}
							},
							"required": ["id", "content", "status"]
						}
					}
				},
				"required": ["todos"]
			}`)),
		},
	}
}

type todoWriteArgs struct {
	Constraints *[]string  `json:"constraints,omitempty"`
	PlanSummary *string    `json:"plan_summary,omitempty"`
	Todos       []todoItem `json:"todos"`
}

func applyTodoWrite(current *planState, argsJSON string, now time.Time) (planState, string, error) {
	var args todoWriteArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return planState{}, "", fmt.Errorf("todo_write: 参数 JSON 解析失败: %w", err)
	}
	next := planState{}
	if current != nil {
		next = *current.clone()
	}
	if args.Constraints != nil {
		cleaned := make([]string, 0, len(*args.Constraints))
		for _, c := range *args.Constraints {
			if trimmed := strings.TrimSpace(c); trimmed != "" {
				cleaned = append(cleaned, trimmed)
			}
		}
		next.Constraints = cleaned
	}
	if args.PlanSummary != nil {
		next.PlanSummary = strings.TrimSpace(*args.PlanSummary)
	}

	todos := make([]todoItem, 0, len(args.Todos))
	for i, item := range args.Todos {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = fmt.Sprintf("step-%d", i+1)
		}
		content := strings.TrimSpace(item.Content)
		if content == "" {
			return planState{}, "", fmt.Errorf("todo_write: todos[%d].content 不能为空", i)
		}
		status := strings.TrimSpace(item.Status)
		switch status {
		case TodoPending, TodoInProgress, TodoCompleted, TodoCancelled:
		default:
			return planState{}, "", fmt.Errorf("todo_write: todos[%d].status %q 非法，必须为 pending/in_progress/completed/cancelled", i, item.Status)
		}
		todos = append(todos, todoItem{ID: id, Content: content, Status: status})
	}
	next.Todos = todos
	next.UpdatedAt = now

	pendingCount, inProgressCount, completedCount := 0, 0, 0
	for _, item := range next.Todos {
		switch item.Status {
		case TodoPending:
			pendingCount++
		case TodoInProgress:
			inProgressCount++
		case TodoCompleted:
			completedCount++
		}
	}
	summary := fmt.Sprintf("任务锚点已更新：约束 %d 条，步骤共 %d 项（进行中 %d / 待办 %d / 已完成 %d）。",
		len(next.Constraints), len(next.Todos), inProgressCount, pendingCount, completedCount)
	return next, summary, nil
}

func formatPlanAnchor(state *planState) string {
	if state == nil || state.empty() {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("[当前任务锚点与工作记忆（请严格遵守以下已确认约束并推进清单）]\n")
	if strings.TrimSpace(state.PlanSummary) != "" {
		sb.WriteString("实施主方案：")
		sb.WriteString(strings.TrimSpace(state.PlanSummary))
		sb.WriteString("\n")
	}
	if len(state.Constraints) > 0 {
		sb.WriteString("已确认约束红线：\n")
		for _, c := range state.Constraints {
			sb.WriteString("- ")
			sb.WriteString(c)
			sb.WriteString("\n")
		}
	}
	if len(state.Todos) > 0 {
		sb.WriteString("步骤进度：\n")
		for _, item := range state.Todos {
			marker := "[ ]"
			switch item.Status {
			case TodoInProgress:
				marker = "[~]"
			case TodoCompleted:
				marker = "[x]"
			case TodoCancelled:
				marker = "[-]"
			}
			sb.WriteString(fmt.Sprintf("- %s (%s) %s\n", marker, item.ID, item.Content))
		}
	}
	sb.WriteString("（注：若上述任务已完结或用户已开启新的独立话题，可直接忽略旧清单，或调用 todo_write 传入空列表清空）")
	return strings.TrimSpace(sb.String())
}

func openTodoItems(state *planState) []todoItem {
	if state == nil || len(state.Todos) == 0 {
		return nil
	}
	var open []todoItem
	for _, item := range state.Todos {
		if item.Status == TodoPending || item.Status == TodoInProgress {
			open = append(open, item)
		}
	}
	return open
}

func loadLatestPlanState(records []TranscriptRecord) *planState {
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Kind != TranscriptPlanState {
			continue
		}
		var state planState
		if err := json.Unmarshal(records[i].Payload, &state); err == nil {
			return &state
		}
	}
	return nil
}

func buildPlanStateRecord(seq int, state planState, now time.Time) TranscriptRecord {
	encoded, _ := json.Marshal(state)
	return TranscriptRecord{
		Seq:       seq,
		Kind:      TranscriptPlanState,
		Payload:   encoded,
		CreatedAt: now,
	}
}
