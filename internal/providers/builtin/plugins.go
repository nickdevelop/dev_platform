package builtin

import (
	"context"
	"strings"
)

// PluginHookAction describes one lifecycle hook binding on a CoderPlugin.
// Mode "prompt" injects Prompt text at the hook point; "script" is reserved
// for future script execution support.
type PluginHookAction struct {
	Mode       string   `json:"mode"`
	Prompt     string   `json:"prompt,omitempty"`
	ToolNames  []string `json:"toolNames,omitempty"`
	ScriptLang string   `json:"scriptLang,omitempty"`
	ScriptCode string   `json:"scriptCode,omitempty"`
}

// CoderPlugin is a configurable, toggleable hook plugin for the builtin coding agent.
type CoderPlugin struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Description       string            `json:"description,omitempty"`
	Enabled           bool              `json:"enabled"`
	BeforeUserMessage *PluginHookAction `json:"beforeUserMessage,omitempty"`
	BeforeToolCall    *PluginHookAction `json:"beforeToolCall,omitempty"`
	AfterToolCall     *PluginHookAction `json:"afterToolCall,omitempty"`
	BeforeTurnEnd     *PluginHookAction `json:"beforeTurnEnd,omitempty"`
	BeforeCompact     *PluginHookAction `json:"beforeCompact,omitempty"`
}

// PluginProvider supplies currently enabled CoderPlugins for a turn.
// Wired at the composition root from platform settings.
type PluginProvider interface {
	ListEnabledPlugins(ctx context.Context) ([]CoderPlugin, error)
}

func (a *PluginHookAction) activePrompt() string {
	if a == nil {
		return ""
	}
	mode := strings.TrimSpace(a.Mode)
	if mode != "" && mode != "prompt" {
		return ""
	}
	return strings.TrimSpace(a.Prompt)
}

func (a *PluginHookAction) matchesTool(toolName string) bool {
	if a == nil {
		return false
	}
	if len(a.ToolNames) == 0 {
		return true
	}
	target := strings.TrimSpace(toolName)
	for _, candidate := range a.ToolNames {
		if strings.TrimSpace(candidate) == target {
			return true
		}
	}
	return false
}
