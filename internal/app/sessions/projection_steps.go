package sessions

import (
	"fmt"
	"time"

	"devplatform/internal/core/agents"
)

func (s *sessionProjectionState) appendTurn(t *projectedTurn) {
	s.turns = append(s.turns, t)
	if len(s.turns) > maxRetainedTurnsPerSession {
		s.turns = s.turns[len(s.turns)-maxRetainedTurnsPerSession:]
	}
}

func (s *sessionProjectionState) activeOrLatestTurn() *projectedTurn {
	if len(s.turns) == 0 {
		return nil
	}
	return s.turns[len(s.turns)-1]
}

func (s *sessionProjectionState) ensureRunningTurn(now time.Time) *projectedTurn {
	if t := s.activeOrLatestTurn(); t != nil && t.phase == agents.TurnStarted {
		return t
	}
	t := &projectedTurn{
		turnID:       fmt.Sprintf("live-%d", now.UnixNano()),
		phase:        agents.TurnStarted,
		startedAt:    now,
		updatedAt:    now,
		phaseLabel:   "正在执行...",
		callIndex:    make(map[string]int),
		touchedFiles: make(map[string]TurnFileChange),
	}
	s.appendTurn(t)
	return t
}

func (s *sessionProjectionState) findTurn(turnID string) *projectedTurn {
	for i := len(s.turns) - 1; i >= 0; i-- {
		if s.turns[i].turnID == turnID {
			return s.turns[i]
		}
	}
	return nil
}

func (t *projectedTurn) updateThinkingStep(text string, final bool, durationMs int64, now time.Time) {
	if len(t.steps) > 0 {
		last := &t.steps[len(t.steps)-1]
		if last.Kind == "thinking" && last.Status == "running" {
			if final {
				if text != "" {
					last.OutputPreview = truncatePreview(text, maxStepPreviewBytes)
				}
				last.Status = "done"
				if durationMs > 0 {
					last.DurationMs = durationMs
				} else if !last.StartedAt.IsZero() {
					last.DurationMs = maxInt64(0, now.Sub(last.StartedAt).Milliseconds())
				}
			} else if text != "" {
				last.OutputPreview = truncatePreview(last.OutputPreview+text, maxStepPreviewBytes)
			}
			return
		}
	}
	if text == "" {
		return
	}
	if len(t.steps) >= maxStepsPerTurn {
		return
	}
	status := "running"
	if final {
		status = "done"
	}
	t.steps = append(t.steps, ProgressStep{
		ID:            fmt.Sprintf("%s-s%d", t.turnID, len(t.steps)+1),
		Kind:          "thinking",
		Target:        "思考过程",
		Status:        status,
		DurationMs:    durationMs,
		OutputPreview: truncatePreview(text, maxStepPreviewBytes),
		StartedAt:     now,
	})
}

func (t *projectedTurn) appendToolCallStep(tc *agents.ToolCallPayload, action agents.ToolAction, target string, now time.Time) {
	// Close any still-running thinking step when a tool call begins.
	if len(t.steps) > 0 {
		last := &t.steps[len(t.steps)-1]
		if last.Kind == "thinking" && last.Status == "running" {
			last.Status = "done"
			if !last.StartedAt.IsZero() {
				last.DurationMs = maxInt64(0, now.Sub(last.StartedAt).Milliseconds())
			}
		}
	}
	if len(t.steps) >= maxStepsPerTurn {
		return
	}
	idx := len(t.steps)
	t.steps = append(t.steps, ProgressStep{
		ID:           fmt.Sprintf("%s-s%d", t.turnID, idx+1),
		Kind:         "tool",
		Action:       action,
		ToolName:     tc.Name,
		CallID:       tc.CallID,
		Target:       target,
		Status:       "running",
		InputPreview: truncatePreview(string(tc.Input), maxStepPreviewBytes),
		StartedAt:    now,
	})
	if tc.CallID != "" {
		t.callIndex[tc.CallID] = idx
	}
}

func (t *projectedTurn) completeToolStep(tr *agents.ToolResultPayload, diffs *agents.ToolResultMetadata, now time.Time) agents.ToolAction {
	idx := -1
	if tr.CallID != "" {
		if found, ok := t.callIndex[tr.CallID]; ok {
			idx = found
		}
	}
	if idx < 0 {
		for i := len(t.steps) - 1; i >= 0; i-- {
			if t.steps[i].Kind == "tool" && t.steps[i].Status == "running" {
				idx = i
				break
			}
		}
	}
	if idx < 0 || idx >= len(t.steps) {
		return ""
	}
	step := &t.steps[idx]
	if tr.IsError {
		step.Status = "error"
	} else {
		step.Status = "done"
	}
	step.OutputPreview = truncatePreview(tr.Output, maxStepPreviewBytes)
	if diffs != nil && len(diffs.Files) > 0 {
		step.Diffs = diffs.Files
	}
	if !step.StartedAt.IsZero() {
		step.DurationMs = maxInt64(0, now.Sub(step.StartedAt).Milliseconds())
	}
	return step.Action
}

func (t *projectedTurn) recordTouchedPath(path, status string, additions, deletions int) {
	clean := normalizeTouchedPath(path)
	if clean == "" {
		return
	}
	if status == "" {
		status = "modified"
	}
	cur := t.touchedFiles[clean]
	cur.Path = clean
	cur.Status = status
	if additions > 0 {
		cur.Additions += additions
	}
	if deletions > 0 {
		cur.Deletions += deletions
	}
	cur.TouchedInTurn = true
	t.touchedFiles[clean] = cur
}

func buildTurnProgress(sessionID string, turn *projectedTurn, now time.Time) TurnProgress {
	completed := 0
	for _, s := range turn.steps {
		if s.Status == "done" || s.Status == "error" {
			completed++
		}
	}
	elapsed := int64(0)
	if !turn.startedAt.IsZero() {
		refEnd := now
		if turn.phase == agents.TurnEnded && !turn.updatedAt.IsZero() {
			refEnd = turn.updatedAt
		}
		if !refEnd.Before(turn.startedAt) {
			elapsed = refEnd.Sub(turn.startedAt).Milliseconds()
		}
	}

	const maxRecent = 5
	start := 0
	if len(turn.steps) > maxRecent {
		start = len(turn.steps) - maxRecent
	}
	recent := make([]ProgressStepSummary, 0, len(turn.steps)-start)
	for _, s := range turn.steps[start:] {
		recent = append(recent, ProgressStepSummary{
			ID:         s.ID,
			Kind:       s.Kind,
			Action:     s.Action,
			ToolName:   s.ToolName,
			Target:     s.Target,
			Status:     s.Status,
			DurationMs: s.DurationMs,
		})
	}

	return TurnProgress{
		SessionID:      sessionID,
		TurnID:         turn.turnID,
		Phase:          turn.phase,
		PhaseLabel:     turn.phaseLabel,
		CurrentAction:  turn.currentAction,
		TotalSteps:     len(turn.steps),
		CompletedSteps: completed,
		ElapsedMs:      elapsed,
		RecentSteps:    recent,
	}
}

func formatToolPhaseLabel(action agents.ToolAction, name, target string) string {
	verb := "调用 " + name
	switch action {
	case agents.ActionRead:
		verb = "读取"
	case agents.ActionEdit:
		verb = "修改"
	case agents.ActionCommand:
		verb = "执行"
	case agents.ActionSearch:
		verb = "搜索"
	case agents.ActionFetch:
		verb = "获取"
	case agents.ActionSubagent:
		verb = "子任务"
	case agents.ActionSkill:
		verb = "加载技能"
	case agents.ActionQuestion:
		verb = "等待确认"
	}
	if target != "" {
		return verb + " " + target
	}
	return verb
}

func turnEndedLabel(outcome agents.TurnOutcome) string {
	switch outcome {
	case agents.TurnCancelled:
		return "已中断"
	case agents.TurnFailed:
		return "执行失败"
	default:
		return "已完成"
	}
}

func truncatePreview(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes <= 32 {
		return s[:maxBytes]
	}
	return s[:maxBytes-14] + "\n…(已截断)"
}

func copyBaseline(in map[string]WorkspaceFileChange) map[string]WorkspaceFileChange {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]WorkspaceFileChange, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func copyTouched(in map[string]TurnFileChange) map[string]TurnFileChange {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]TurnFileChange, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
