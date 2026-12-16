package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// PrepareContextArgs is passed to PrepareContextHook handlers before each LLM call.
type PrepareContextArgs struct {
	SessionID string
	Directory string
	Endpoint  ModelEndpoint
	Messages  *[]contextMessage
}

// BeforeToolCallArgs is passed to BeforeToolCallHook handlers before a tool runs.
// Returning a non-nil error blocks execution and returns the error as an isError tool result.
type BeforeToolCallArgs struct {
	SessionID string
	Directory string
	ToolName  string
	InputJSON string
	Schema    *toolSchema
}

// AfterToolCallArgs is passed to AfterToolCallHook handlers after a tool finishes.
type AfterToolCallArgs struct {
	SessionID string
	Directory string
	ToolName  string
	InputJSON string
	Output    *string
	IsError   *bool
}

// BeforeUserMessageArgs is passed to BeforeUserMessageHook handlers once per user message
// before building the LLM prompt, allowing prompt rewriting or enrichment.
type BeforeUserMessageArgs struct {
	SessionID string
	Directory string
	Text      *string
}

// BeforeTurnEndArgs is passed to BeforeTurnEndHook handlers when the model produces
// no tool calls and is about to finish the turn. Setting InjectPrompt interrupts
// completion, appends the prompt to LLM context (without a user chat bubble), and
// continues the turn loop.
type BeforeTurnEndArgs struct {
	SessionID     string
	Directory     string
	TurnID        string
	AssistantText string
	InjectPrompt  *string
}

// BeforeCompactArgs is passed to BeforeCompactHook handlers prior to context compaction.
// Returning an error cancels the compaction attempt.
type BeforeCompactArgs struct {
	SessionID   string
	Directory   string
	Endpoint    ModelEndpoint
	Records     []TranscriptRecord
	ExtraPrompt *string
}

type (
	BeforeUserMessageHook func(ctx context.Context, args *BeforeUserMessageArgs) error
	PrepareContextHook    func(ctx context.Context, args *PrepareContextArgs) error
	BeforeToolCallHook    func(ctx context.Context, args *BeforeToolCallArgs) error
	AfterToolCallHook     func(ctx context.Context, args *AfterToolCallArgs)
	BeforeTurnEndHook     func(ctx context.Context, args *BeforeTurnEndArgs) error
	BeforeCompactHook     func(ctx context.Context, args *BeforeCompactArgs) error
)

// HookPipeline holds extensible lifecycle hooks around the agent loop.
// Builtin defenses (schema validation, context compaction) and future extensions
// attach to these seams without coupling into the loop core.
type HookPipeline struct {
	BeforeUserMessage []BeforeUserMessageHook
	PrepareContext    []PrepareContextHook
	BeforeToolCall    []BeforeToolCallHook
	AfterToolCall     []AfterToolCallHook
	BeforeTurnEnd     []BeforeTurnEndHook
	BeforeCompact     []BeforeCompactHook
}

func (hp *HookPipeline) runBeforeUserMessage(ctx context.Context, args *BeforeUserMessageArgs) error {
	if hp == nil {
		return nil
	}
	for _, h := range hp.BeforeUserMessage {
		if h == nil {
			continue
		}
		if err := h(ctx, args); err != nil {
			return err
		}
	}
	return nil
}

func (hp *HookPipeline) runPrepareContext(ctx context.Context, args *PrepareContextArgs) error {
	if hp == nil {
		return nil
	}
	for _, h := range hp.PrepareContext {
		if h == nil {
			continue
		}
		if err := h(ctx, args); err != nil {
			return err
		}
	}
	return nil
}

func (hp *HookPipeline) runBeforeToolCall(ctx context.Context, args *BeforeToolCallArgs) error {
	if hp == nil {
		return nil
	}
	for _, h := range hp.BeforeToolCall {
		if h == nil {
			continue
		}
		if err := h(ctx, args); err != nil {
			return err
		}
	}
	return nil
}

func (hp *HookPipeline) runAfterToolCall(ctx context.Context, args *AfterToolCallArgs) {
	if hp == nil {
		return
	}
	for _, h := range hp.AfterToolCall {
		if h == nil {
			continue
		}
		h(ctx, args)
	}
}

func (hp *HookPipeline) runBeforeTurnEnd(ctx context.Context, args *BeforeTurnEndArgs) error {
	if hp == nil {
		return nil
	}
	for _, h := range hp.BeforeTurnEnd {
		if h == nil {
			continue
		}
		if err := h(ctx, args); err != nil {
			return err
		}
	}
	return nil
}

func (hp *HookPipeline) runBeforeCompact(ctx context.Context, args *BeforeCompactArgs) error {
	if hp == nil {
		return nil
	}
	for _, h := range hp.BeforeCompact {
		if h == nil {
			continue
		}
		if err := h(ctx, args); err != nil {
			return err
		}
	}
	return nil
}

// validateToolSchemaArgs performs lightweight JSON Schema validation (required fields
// and basic JSON types) before invoking a tool handler.
func validateToolSchemaArgs(_ context.Context, args *BeforeToolCallArgs) error {
	if args == nil || args.Schema == nil {
		return nil
	}
	params := args.Schema.Function.Parameters
	if len(params) == 0 {
		return nil
	}

	raw := strings.TrimSpace(args.InputJSON)
	if raw == "" {
		raw = "{}"
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return fmt.Errorf("工具参数不是合法的 JSON 对象: %v", err)
	}
	if obj == nil {
		obj = map[string]any{}
	}

	if reqRaw, ok := params["required"]; ok {
		if reqSlice, ok := toStringSlice(reqRaw); ok {
			for _, field := range reqSlice {
				val, exists := obj[field]
				if !exists || val == nil {
					return fmt.Errorf("缺少必填参数 %q", field)
				}
			}
		}
	}

	if props, ok := params["properties"].(map[string]any); ok {
		for field, val := range obj {
			if val == nil {
				continue
			}
			propSpec, ok := props[field].(map[string]any)
			if !ok {
				continue
			}
			expectedType, _ := propSpec["type"].(string)
			if expectedType != "" && !matchesJSONType(val, expectedType) {
				return fmt.Errorf("参数 %q 类型错误：期望 %s", field, expectedType)
			}
		}
	}
	return nil
}

func toStringSlice(v any) ([]string, bool) {
	switch s := v.(type) {
	case []string:
		return s, true
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if str, ok := item.(string); ok {
				out = append(out, str)
			}
		}
		return out, true
	default:
		return nil, false
	}
}

func matchesJSONType(val any, expected string) bool {
	switch expected {
	case "string":
		_, ok := val.(string)
		return ok
	case "boolean":
		_, ok := val.(bool)
		return ok
	case "integer":
		f, ok := val.(float64)
		return ok && f == float64(int64(f))
	case "number":
		_, ok := val.(float64)
		return ok
	case "array":
		_, ok := val.([]any)
		return ok
	case "object":
		_, ok := val.(map[string]any)
		return ok
	default:
		return true
	}
}

const doomLoopFailureThreshold = 3

// doomLoopTracker detects repeated identical tool invocations within a turn.
// By default it tracks consecutive failing calls; when detectRepeat is true,
// consecutive identical calls are treated as no-progress loops regardless of isErr.
type doomLoopTracker struct {
	detectRepeat bool
	lastSig      string
	count        int
}

// observe records one tool call outcome and returns true when the threshold is hit.
func (d *doomLoopTracker) observe(toolName, inputJSON string, isErr bool) bool {
	tripped, _ := d.observeWithReason(toolName, inputJSON, isErr)
	return tripped
}

func (d *doomLoopTracker) observeWithReason(toolName, inputJSON string, isErr bool) (bool, string) {
	if !isErr && !d.detectRepeat {
		d.lastSig = ""
		d.count = 0
		return false, ""
	}
	sig := toolName + "|" + normalizeToolArguments(inputJSON)
	if sig == d.lastSig {
		d.count++
	} else {
		d.lastSig = sig
		d.count = 1
	}
	if d.count >= doomLoopFailureThreshold {
		d.count = 0
		if isErr {
			return true, "连续失败"
		}
		return true, "连续重复相同调用"
	}
	return false, ""
}

func isRetryableStreamError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	retryables := []string{
		"429",
		"rate limit",
		"too many requests",
		"status 500",
		"status 502",
		"status 503",
		"status 504",
		"502 bad gateway",
		"503 service unavailable",
		"504 gateway timeout",
		"connection reset",
		"broken pipe",
		"unexpected eof",
		"tls handshake timeout",
		"i/o timeout",
	}
	for _, r := range retryables {
		if strings.Contains(msg, r) {
			return true
		}
	}
	return false
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
