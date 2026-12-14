package builtin

import (
	"fmt"
	"strings"

	"devplatform/internal/core/agents"
	"devplatform/internal/providers/builtin/tools"
)

type microCompactConfig struct {
	KeepRecentToolResults int
	MinPruneChars         int
}

func defaultMicroCompactConfig() microCompactConfig {
	return microCompactConfig{
		KeepRecentToolResults: 6,
		MinPruneChars:         1500,
	}
}

// microCompactMessages shrinks stale, bulky tool results in older turns before
// hitting the full LLM summarization checkpoint. It never mutates the input
// slice or persisted transcript records, preserving the latest tool outputs and
// small/control tool outputs verbatim.
func microCompactMessages(messages []contextMessage, cfg microCompactConfig) []contextMessage {
	if len(messages) == 0 {
		return nil
	}
	if cfg.KeepRecentToolResults <= 0 {
		cfg.KeepRecentToolResults = 6
	}
	if cfg.MinPruneChars <= 0 {
		cfg.MinPruneChars = 1500
	}

	// Collect indices of all tool result messages from oldest to newest.
	var toolIndices []int
	for i, msg := range messages {
		if msg.Role == "tool" {
			toolIndices = append(toolIndices, i)
		}
	}
	if len(toolIndices) <= cfg.KeepRecentToolResults {
		out := make([]contextMessage, len(messages))
		copy(out, messages)
		return out
	}

	cutoff := len(toolIndices) - cfg.KeepRecentToolResults
	pruneCandidates := make(map[int]bool, cutoff)
	for _, idx := range toolIndices[:cutoff] {
		pruneCandidates[idx] = true
	}

	// Build a fallback callId -> (name, args) lookup in case ToolName was not set directly.
	callMeta := make(map[string]contextToolCall)
	for _, msg := range messages {
		for _, tc := range msg.ToolCalls {
			if tc.ID != "" {
				callMeta[tc.ID] = tc
			}
		}
	}

	out := make([]contextMessage, len(messages))
	copy(out, messages)
	for idx := range pruneCandidates {
		msg := out[idx]
		if len(msg.Text) <= cfg.MinPruneChars {
			continue
		}
		toolName := msg.ToolName
		toolArgs := msg.ToolArgs
		if toolName == "" && msg.ToolCallID != "" {
			if tc, ok := callMeta[msg.ToolCallID]; ok {
				toolName = tc.Name
				toolArgs = tc.Arguments
			}
		}
		if isProtectedFromMicroCompact(toolName) {
			continue
		}
		msg.Text = formatPrunedToolOutput(toolName, toolArgs, len(msg.Text))
		out[idx] = msg
	}
	return out
}

func isProtectedFromMicroCompact(toolName string) bool {
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case tools.ToolAskUser, toolTodoWrite, toolSubagent:
		return true
	default:
		return false
	}
}

func formatPrunedToolOutput(toolName, toolArgs string, rawChars int) string {
	label := strings.TrimSpace(toolName)
	if label == "" {
		label = "tool"
	}
	target := strings.TrimSpace(agents.ExtractToolTarget(label, []byte(toolArgs)))
	if target != "" {
		return fmt.Sprintf("[较早工具输出已微压缩：%s(%s)，原始约 %d 字符。如需精确细节请重新调用该工具]", label, target, rawChars)
	}
	return fmt.Sprintf("[较早工具输出已微压缩：%s，原始约 %d 字符。如需精确细节请重新调用该工具]", label, rawChars)
}
