package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"devplatform/internal/core/agents"
	"devplatform/internal/core/llm"
	"devplatform/internal/providers/builtin/tools"
)

// turn is one in-flight conversation turn: its context cancels on interrupt
// or instance stop, and its id pairs the started and ended boundary events.
type turn struct {
	id     string
	ctx    context.Context
	cancel context.CancelFunc
}

// systemPrompt assembles the multi-tiered turn system prompt (platform, user,
// and project AGENTS.md, available skills, and environment brief).
func (a *Adapter) systemPrompt(ctx context.Context, directory string) string {
	if a.prompts != nil {
		return a.prompts.assemble(ctx, directory)
	}
	return "你是 dev_platform 平台的内置智能编码 Agent，直接操作用户的项目工作区。"
}

// resolveEndpoint maps the session's model choice onto an endpoint, falling
// back to the first enabled model when no choice was made.
func (a *Adapter) resolveEndpoint(ctx context.Context, model string) (ModelEndpoint, error) {
	if strings.TrimSpace(model) != "" {
		return a.resolver.ResolveModel(ctx, model)
	}
	models, err := a.resolver.ListModels(ctx)
	if err != nil {
		return ModelEndpoint{}, fmt.Errorf("builtin: list models: %w", err)
	}
	if len(models) == 0 {
		return ModelEndpoint{}, ErrNoModels
	}
	return a.resolver.ResolveModel(ctx, models[0].ID)
}

// runTurn drives one user turn: it records the user message, loops streaming
// completions and tool executions, publishes events on the instance stream
// and persists the transcript to the platform database. All failures settle
// into a turn-failed event; nothing panics out of the goroutine.
func (a *Adapter) runTurn(inst *instance, ref agents.SessionRef, state *sessionState, current *turn, message agents.SendMessageRequest) {
	defer func() {
		a.mu.Lock()
		if state.running == current {
			state.running = nil
			state.cancelled = nil
			state.steering = nil
		}
		a.mu.Unlock()
		current.cancel()
	}()
	ctx := current.ctx
	now := a.now()

	// Snapshot the persisted transcript before recording this turn's message:
	// the rebuilt context must hold prior turns only, otherwise the fresh user
	// message would appear twice in the request.
	records, err := a.loadTranscriptRecords(ctx, ref.SessionID)
	if err != nil {
		a.failTurn(inst, ref, current, "history_load_failed", err.Error())
		return
	}

	enabledPlugins := a.loadEnabledPlugins(ctx)
	currentUserMsg := a.buildTurnUserMessage(ctx, ref.SessionID, inst.directory, message, ModelEndpoint{SupportsImage: true}, enabledPlugins)

	// Record and publish the user message, then open the turn.
	a.recordSession(ref, state, func(seq int) ([]TranscriptRecord, error) {
		return []TranscriptRecord{buildUserRecordWithContext(seq, message, currentUserMsg.Text, now)}, nil
	})
	inst.publish(agents.NormalizedEvent{
		Type:      agents.EventMessage,
		SessionID: ref.SessionID,
		Timestamp: now,
		Message:   &agents.MessagePayload{Role: "user", Text: message.Text, Images: message.Images, Final: true},
	})
	inst.publish(agents.NormalizedEvent{
		Type:      agents.EventTurn,
		SessionID: ref.SessionID,
		Timestamp: now,
		Turn:      &agents.TurnPayload{ID: current.id, Phase: agents.TurnStarted},
	})

	endpoint, err := a.resolveEndpoint(ctx, state.model)
	if err != nil {
		a.failTurn(inst, ref, current, "model_unavailable", err.Error())
		return
	}
	if !endpoint.SupportsImage {
		currentUserMsg.Images = nil
	}
	_ = a.store.SetModel(ctx, ref.SessionID, endpoint.ModelID)

	// Rebuild the conversation context from the pre-turn snapshot (so a
	// session survives restarts) and add the fresh user message exactly once.
	// Keep systemPrompt static for prompt cache stability; per-turn volatile
	// context (clock, recalled memory) rides on the current user message and
	// is persisted in ContextText so future turns keep an identical prefix.
	staticPrompt := a.systemPrompt(ctx, inst.directory)
	rebuildMessages := func(currentUserMsg contextMessage) ([]contextMessage, error) {
		latestRecords, lerr := a.loadTranscriptRecords(ctx, ref.SessionID)
		if lerr != nil {
			return nil, lerr
		}
		history := renderHistoryMessages(latestRecords, endpoint)
		out := make([]contextMessage, 0, len(history)+2)
		if staticPrompt != "" {
			out = append(out, textContextMessage("system", staticPrompt))
		}
		out = append(out, history...)
		if len(out) == 0 || out[len(out)-1].Role != "user" {
			out = append(out, currentUserMsg)
		}
		return out, nil
	}

	if restoredPlan := loadLatestPlanState(records); restoredPlan != nil {
		a.mu.Lock()
		if state.plan == nil {
			state.plan = restoredPlan
		}
		a.mu.Unlock()
	}

	messages := make([]contextMessage, 0, len(records)+2)
	if staticPrompt != "" {
		messages = append(messages, textContextMessage("system", staticPrompt))
	}
	messages = append(messages, renderHistoryMessages(records, endpoint)...)
	messages = append(messages, currentUserMsg)

	var extTools []ExternalToolDef
	if a.externalTools != nil {
		if list, lErr := a.externalTools.ListTools(ctx); lErr == nil {
			extTools = list
		}
	}
	schemas, extMap := buildSchemas(a.registry, a.kernelToolSchemas(), extTools)
	schemaByName := indexToolSchemas(schemas)
	mode := a.permMode()
	if state.permissionMode != "" {
		mode = state.permissionMode
	}
	execMode := a.sessionExecutionMode(state)
	limit := a.stepLimit()
	doom := &doomLoopTracker{}
	verifyState := &turnVerifyState{editedFiles: make(map[string]bool)}
	overflowRetries := 0
	firedEndPlugins := make(map[string]bool)
	endHookFired := false
	for steps := 1; ctx.Err() == nil; steps++ {
		if limit > 0 && steps > limit {
			a.failTurn(inst, ref, current, "step_limit",
				fmt.Sprintf("单轮工具调用已达安全上限（%d 步），回合已自动终止。", limit))
			return
		}

		reqMessages, updatedMessages, prepErr := a.prepareStepMessages(ctx, ref, state, execMode, inst.directory, endpoint, messages, currentUserMsg, rebuildMessages, enabledPlugins)
		if prepErr != nil {
			a.failTurn(inst, ref, current, "hook_error", prepErr.Error())
			return
		}
		messages = updatedMessages

		stepStartTime := time.Now()

		var reasoningBuf strings.Builder
		var reasoningStartedAt time.Time
		reasoningFlushed := false
		flushReasoning := func(fullText string) {
			if reasoningFlushed {
				return
			}
			text := fullText
			if text == "" {
				text = reasoningBuf.String()
			}
			if text == "" {
				return
			}
			reasoningFlushed = true
			durMs := int64(0)
			if !reasoningStartedAt.IsZero() {
				durMs = time.Since(reasoningStartedAt).Milliseconds()
			} else {
				durMs = time.Since(stepStartTime).Milliseconds()
			}
			inst.publish(agents.NormalizedEvent{
				Type:      agents.EventThinking,
				SessionID: ref.SessionID,
				Timestamp: a.now(),
				Thinking:  &agents.ThinkingPayload{Text: text, Final: true, DurationMs: durMs},
			})
		}

		// Deltas are published as they arrive. Buffering them until the
		// completion ends put the step's text behind the tool calls it
		// preceded, so a client saw the card before the sentence explaining it.
		// Reasoning closes as soon as the model transitions into text or tool
		// calls so settled thinking precedes assistant speech in live order.
		result, streamErr := a.streamWithRetry(ctx, endpoint, reqMessages, schemas, func(delta streamDelta) {
			if delta.Reasoning != "" {
				if reasoningStartedAt.IsZero() {
					reasoningStartedAt = time.Now()
				}
				reasoningBuf.WriteString(delta.Reasoning)
			}
			if (delta.Text != "" || len(delta.ToolCalls) > 0) && reasoningBuf.Len() > 0 && !reasoningFlushed {
				flushReasoning("")
			}
			for _, event := range mapStreamDelta(ref, delta, a.now()) {
				inst.publish(event)
			}
		})
		if streamErr != nil {
			if ctx.Err() != nil {
				a.cancelTurn(inst, ref, current)
				return
			}
			// Passive overflow recovery: compact older turns and retry when the
			// provider rejects the request for exceeding context length.
			if isContextOverflowError(streamErr) && overflowRetries < maxOverflowCompactionRetries {
				overflowRetries++
				keepTokens := contextWindowFor(endpoint) / (compactionKeepFraction * 2)
				if compacted, cerr := a.tryCompact(ctx, ref, state, inst.directory, endpoint, keepTokens, true, enabledPlugins); cerr == nil && compacted {
					if rebuilt, rerr := rebuildMessages(currentUserMsg); rerr == nil {
						messages = rebuilt
						steps--
						continue
					}
				}
			}
			a.failTurn(inst, ref, current, "model_error", streamErr.Error())
			return
		}
		logStepUsage(ref.SessionID, "main", steps, endpoint.ModelID, result.Usage, time.Since(stepStartTime))

		// Reasoning closes with a full-snapshot final per completion call when not
		// already flushed prior to streamed output.
		if !reasoningFlushed && result.Reasoning != "" {
			flushReasoning(result.Reasoning)
		}

		if len(result.ToolCalls) == 0 {
			if steerMsgs := a.popSteering(state); len(steerMsgs) > 0 {
				a.applySteeringMessages(ctx, inst, ref, state, endpoint, &messages, steerMsgs, enabledPlugins)
				continue
			}
			if endPrompt := a.collectBeforeTurnEndPrompt(ctx, ref.SessionID, inst.directory, current.id, state, execMode, verifyState, result.Text, enabledPlugins, firedEndPlugins, &endHookFired); endPrompt != "" {
				// Record the assistant's interim reply into context so the next
				// completion sees what it was about to finish with, then inject
				// the internal self-check prompt without emitting a user bubble.
				if strings.TrimSpace(result.Text) != "" {
					messages = append(messages, textContextMessage("assistant", result.Text))
				}
				messages = append(messages, textContextMessage("user", endPrompt))
				continue
			}
			a.finalizeTurn(inst, ref, state, current, endpoint, message.Text, result)
			return
		}

		// One assistant handoff message carries every tool call of the step;
		// each tool result answers against its call id. The handoff records only
		// the assistant's note: executeToolCall is the single write point of the
		// call records, so replay never sees a duplicated invocation.
		messages = append(messages, contextMessage{Role: "assistant", Text: result.Text, ToolCalls: wireCallsToContext(result.ToolCalls)})
		a.recordSession(ref, state, func(seq int) ([]TranscriptRecord, error) {
			return buildAssistantNoteRecords(seq, result, a.now()), nil
		})

		if exit := a.executeToolBatch(ctx, inst, ref, state, mode, execMode, endpoint, current, &messages, result.ToolCalls, extMap, schemaByName, enabledPlugins, doom, verifyState); exit == toolLoopExitCancelled {
			a.cancelTurn(inst, ref, current)
			return
		}
	}
	// ctx.Err() guarded the loop: the only way out here is an interrupt.
	a.cancelTurn(inst, ref, current)
}

// finalizeTurn settles a successful turn: the final assistant text is
// published as a full-snapshot close (the workbench replaces its accumulated
// stream prefix with it), persisted, and the turn boundary published.
func (a *Adapter) finalizeTurn(inst *instance, ref agents.SessionRef, state *sessionState, current *turn, endpoint ModelEndpoint, userText string, result *assistantResult) {
	a.recordSession(ref, state, func(seq int) ([]TranscriptRecord, error) {
		return buildAssistantRecords(seq, result, a.now()), nil
	})
	inst.publish(agents.NormalizedEvent{
		Type:      agents.EventMessage,
		SessionID: ref.SessionID,
		Timestamp: a.now(),
		Message: &agents.MessagePayload{
			Role:  "assistant",
			Text:  result.Text,
			Final: true,
			Model: &agents.MessageModel{ID: endpoint.ModelID},
		},
	})
	inst.publish(agents.NormalizedEvent{
		Type:      agents.EventTurn,
		SessionID: ref.SessionID,
		Timestamp: a.now(),
		Turn:      &agents.TurnPayload{ID: current.id, Phase: agents.TurnEnded, Outcome: agents.TurnCompleted},
	})
	if a.memoryHook != nil {
		a.memoryHook.OnTurnCompleted(inst.directory, ref.SessionID, userText, result.Text)
	}
}

// failTurn publishes the failure, records the error and closes the turn.
func (a *Adapter) failTurn(inst *instance, ref agents.SessionRef, current *turn, code, text string) {
	inst.publish(agents.NormalizedEvent{
		Type:      agents.EventError,
		SessionID: ref.SessionID,
		Timestamp: a.now(),
		Error:     &agents.ErrorPayload{Code: code, Message: text},
	})
	inst.publish(agents.NormalizedEvent{
		Type:      agents.EventTurn,
		SessionID: ref.SessionID,
		Timestamp: a.now(),
		Turn:      &agents.TurnPayload{ID: current.id, Phase: agents.TurnEnded, Outcome: agents.TurnFailed},
	})
}

// cancelTurn closes an interrupted turn. Anything the model already streamed
// is lost to the stream but the user message and any tool records are kept,
// so a later turn still knows what happened so far.
func (a *Adapter) cancelTurn(inst *instance, ref agents.SessionRef, current *turn) {
	inst.publish(agents.NormalizedEvent{
		Type:      agents.EventTurn,
		SessionID: ref.SessionID,
		Timestamp: a.now(),
		Turn:      &agents.TurnPayload{ID: current.id, Phase: agents.TurnEnded, Outcome: agents.TurnCancelled},
	})
}

// loopExit reports how one tool invocation affected the turn loop.
type toolLoopExit int

const (
	toolLoopExitContinue toolLoopExit = iota
	toolLoopExitCancelled
)

// executeToolCall funnels one tool invocation through the announcement, the
// permission gate, the execution and the result recording. It appends the
// tool result message so the next completion sees the outcome.
func (a *Adapter) executeToolCall(
	ctx context.Context,
	inst *instance,
	ref agents.SessionRef,
	state *sessionState,
	mode string,
	execMode string,
	endpoint ModelEndpoint,
	current *turn,
	messages *[]contextMessage,
	call wireToolCall,
	extMap map[string]ExternalToolDef,
	schemaByName map[string]*toolSchema,
	enabledPlugins []CoderPlugin,
	verifyState *turnVerifyState,
) (toolLoopExit, bool) {
	callID := call.ID
	if callID == "" {
		callID = fmt.Sprintf("call-%d", time.Now().UnixNano())
	}
	toolName := call.Function.Name
	inputJSON := call.Function.Arguments

	var extMeta *ExternalToolDef
	if ext, ok := extMap[toolName]; ok {
		extCopy := ext
		extMeta = &extCopy
	}
	planBlocked := execMode == "plan" && isBlockedInPlanMode(toolName, extMeta)
	needsApproval := !planBlocked && requiresApprovalForCall(toolName, inputJSON, extMeta)

	// Announce the invocation with its raw arguments; the stored transcript
	// keeps the full arguments too, so both sides stay honest.
	a.announceToolCall(inst, ref, state, callID, toolName, inputJSON, needsApproval)

	if planBlocked {
		output := "当前处于 Plan（只读规划）模式，禁止修改文件或执行写命令。请继续使用只读工具或 `subagent` 调研，使用 `todo_write` 整理方案与步骤，并向用户汇报方案等待切换至 Build 模式后再执行。"
		a.publishToolResult(inst, ref, state, callID, output, true)
		*messages = append(*messages, contextMessage{
			Role:       "tool",
			Text:       output,
			ToolCallID: callID,
			ToolName:   toolName,
			ToolArgs:   inputJSON,
		})
		return toolLoopExitContinue, true
	}

	approved, cancelled := true, false
	if needsApproval && mode == PermissionModeConfirm {
		approved, cancelled = a.gateToolCall(ctx, inst, ref, state, toolName, inputJSON)
	}
	if cancelled {
		// The call was announced before the interrupt landed. Answer it anyway,
		// so the card settles instead of showing "running" forever.
		a.publishToolResult(inst, ref, state, callID, "工具调用已中断，未产生结果。", true)
		return toolLoopExitCancelled, true
	}
	var output string
	var isErr bool
	if !approved {
		output = "用户拒绝本次执行。如果需要继续，请先解释方案并重新请求授权。"
		isErr = true
	} else {
		var runCancelled bool
		output, isErr, runCancelled = a.invokeToolWithHooks(ctx, inst, ref, state, endpoint, toolName, inputJSON, extMeta, schemaByName, enabledPlugins)
		if runCancelled {
			a.publishToolResult(inst, ref, state, callID, "工具调用已中断，未产生结果。", true)
			return toolLoopExitCancelled, true
		}
		verifyState.observe(toolName, inputJSON, isErr)
	}
	// Publish the raw tool output; the stored transcript keeps the same
	// model-facing output so later turns rebuild an honest context.
	a.publishToolResult(inst, ref, state, callID, output, isErr)

	*messages = append(*messages, contextMessage{
		Role:       "tool",
		Text:       output,
		ToolCallID: callID,
		ToolName:   toolName,
		ToolArgs:   inputJSON,
	})
	return toolLoopExitContinue, isErr
}

// publishToolResult publishes one tool outcome and records it. The event and
// the record always carry the same call id, so a replay pairs them exactly as
// the live stream did.
func (a *Adapter) publishToolResult(inst *instance, ref agents.SessionRef, state *sessionState, callID, output string, isErr bool) {
	inst.publish(agents.NormalizedEvent{
		Type:      agents.EventToolResult,
		SessionID: ref.SessionID,
		Timestamp: a.now(),
		ToolResult: &agents.ToolResultPayload{
			CallID:  callID,
			Output:  output,
			IsError: isErr,
		},
	})
	a.recordSession(ref, state, func(seq int) ([]TranscriptRecord, error) {
		return []TranscriptRecord{buildToolResultRecord(seq, callID, output, isErr, a.now())}, nil
	})
}

// gateToolCall blocks for a permission decision in confirm mode. It reports
// whether the call is approved and whether the turn was cancelled instead of
// answered. An "always" decision remembers the invocation class for the rest
// of the runtime session; approvals do not survive a restart, like the
// approvals of every other backend.
func (a *Adapter) gateToolCall(ctx context.Context, inst *instance, ref agents.SessionRef, state *sessionState, toolName, inputJSON string) (bool, bool) {
	class := approvalClass(toolName, inputJSON)
	if a.sessionApproved(ref.InstanceID, ref.SessionID, class) {
		return true, false
	}

	requestID := ""
	if id, err := a.newID(); err == nil {
		requestID = id
	} else {
		requestID = fmt.Sprintf("perm-%d", time.Now().UnixNano())
	}
	var resources []string
	if target := approvalTarget(inputJSON); target != "" {
		resources = []string{target}
	} else {
		resources = []string{inst.directory}
	}
	permMessage := "内置 Agent 请求执行 " + toolName + " 操作"
	if toolName == tools.ToolBash && tools.IsHighRiskBashCommand(tools.ExtractBashCommand(inputJSON)) {
		permMessage = "⚠️ 高风险命令请求执行 bash 操作，请仔细核对后再放行"
	}
	request := agents.PermissionRequest{
		ID:        requestID,
		SessionID: ref.SessionID,
		Action:    toolName,
		Resources: resources,
		Message:   permMessage,
	}
	pending := &permissionPending{request: request, decision: make(chan string, 1)}

	inst.publish(agents.NormalizedEvent{
		Type:      agents.EventInteraction,
		SessionID: ref.SessionID,
		Timestamp: a.now(),
		Interaction: &agents.InteractionPayload{
			ID:         requestID,
			Kind:       agents.InteractionPermission,
			Phase:      agents.InteractionRequested,
			Permission: &request,
		},
	})

	a.mu.Lock()
	a.pending[requestID] = pending
	state.pending[requestID] = pending
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		delete(a.pending, requestID)
		delete(state.pending, requestID)
		a.mu.Unlock()
		inst.publish(agents.NormalizedEvent{
			Type:      agents.EventInteraction,
			SessionID: ref.SessionID,
			Timestamp: a.now(),
			Interaction: &agents.InteractionPayload{
				ID:    requestID,
				Kind:  agents.InteractionPermission,
				Phase: agents.InteractionResolved,
			},
		})
	}()

	select {
	case <-ctx.Done():
		return false, true
	case decision := <-pending.decision:
		switch decision {
		case "always":
			a.rememberApproval(ref.InstanceID, ref.SessionID, class)
			return true, false
		case "reject":
			return false, false
		default:
			return true, false
		}
	}
}

// approvalClass builds the "always"-approval key of one invocation. Paths
// collapse to their requested form so repeated edits of one file share a
// rule; commands collapse to the first line so repeated identical commands
// share a rule.
func approvalClass(toolName, inputJSON string) string {
	var args map[string]any
	_ = json.Unmarshal([]byte(inputJSON), &args)
	if path, ok := args["path"].(string); ok && path != "" {
		return toolName + "|" + path
	}
	if command, ok := args["command"].(string); ok && command != "" {
		return toolName + "|" + firstLine(command)
	}
	return toolName
}

// approvalTarget extracts the confirmation card's human-readable resource.
func approvalTarget(inputJSON string) string {
	var args map[string]any
	if err := json.Unmarshal([]byte(inputJSON), &args); err == nil {
		if path, ok := args["path"].(string); ok && path != "" {
			return path
		}
		if command, ok := args["command"].(string); ok && command != "" {
			return firstLine(command)
		}
	}
	return ""
}

func firstLine(value string) string {
	if index := strings.IndexAny(value, "\r\n"); index >= 0 {
		return value[:index]
	}
	return value
}

// jsonOrString encodes plain text content as a JSON string for the wire.
func jsonOrString(text string) json.RawMessage {
	encoded, _ := json.Marshal(text)
	return encoded
}

// mapStreamDelta maps one model stream delta onto normalized events:
// reasoning becomes thinking chunks and text becomes message chunks. Chunk
// events are not persisted; only the final aggregates are.
func mapStreamDelta(ref agents.SessionRef, delta streamDelta, now time.Time) []agents.NormalizedEvent {
	events := make([]agents.NormalizedEvent, 0, 2)
	if delta.Reasoning != "" {
		events = append(events, agents.NormalizedEvent{
			Type:      agents.EventThinking,
			SessionID: ref.SessionID,
			Timestamp: now,
			Thinking:  &agents.ThinkingPayload{Text: delta.Reasoning},
		})
	}
	if delta.Text != "" {
		events = append(events, agents.NormalizedEvent{
			Type:      agents.EventMessage,
			SessionID: ref.SessionID,
			Timestamp: now,
			Message:   &agents.MessagePayload{Role: "assistant", Text: delta.Text},
		})
	}
	return events
}

// recordSession persists a batch of transcript records, allocating sequence
// numbers from the session's counter, seeded from the store after a restart.
func (a *Adapter) recordSession(ref agents.SessionRef, state *sessionState, build func(seq int) ([]TranscriptRecord, error)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if state.recordSeq == 0 {
		state.recordSeq = a.seededRecordCount(ref.SessionID)
	}
	records, err := build(state.recordSeq + 1)
	if err != nil {
		return
	}
	state.recordSeq += len(records)
	_ = a.store.Append(context.Background(), ref.SessionID, records)
}

// seededRecordCount recovers the record counter for a session restored after
// a restart by counting its stored transcript. The adapter lock is held.
func (a *Adapter) seededRecordCount(sessionID string) int {
	if sessionID == "" {
		return 0
	}
	records, err := a.store.Load(context.Background(), sessionID)
	if err != nil {
		return 0
	}
	return len(records)
}

func (a *Adapter) loadEnabledPlugins(ctx context.Context) []CoderPlugin {
	if a.plugins == nil {
		return nil
	}
	list, err := a.plugins.ListEnabledPlugins(ctx)
	if err != nil {
		return nil
	}
	return list
}

func (a *Adapter) buildTurnUserMessage(ctx context.Context, sessionID, directory string, message agents.SendMessageRequest, endpoint ModelEndpoint, plugins []CoderPlugin) contextMessage {
	enriched := message
	if err := a.hooks.runBeforeUserMessage(ctx, &BeforeUserMessageArgs{
		SessionID: sessionID,
		Directory: directory,
		Text:      &enriched.Text,
	}); err == nil {
		// Hook may have rewritten enriched.Text directly.
	}
	var pluginPrompts []string
	for _, p := range plugins {
		if prompt := p.BeforeUserMessage.activePrompt(); prompt != "" {
			pluginPrompts = append(pluginPrompts, fmt.Sprintf("[%s]\n%s", p.Name, prompt))
		}
	}

	var prefixes []string
	if a.prompts != nil {
		if brief := strings.TrimSpace(a.prompts.dynamicBrief()); brief != "" {
			prefixes = append(prefixes, brief)
		}
	}
	if a.memoryHook != nil && strings.TrimSpace(enriched.Text) != "" {
		if recalled, rErr := a.memoryHook.RecallContext(ctx, directory, enriched.Text); rErr == nil && strings.TrimSpace(recalled) != "" {
			prefixes = append(prefixes, strings.TrimSpace(recalled))
		}
	}
	if len(pluginPrompts) > 0 {
		prefixes = append(prefixes, "[Plugin 提示词注入]\n"+strings.Join(pluginPrompts, "\n\n"))
	}
	if len(prefixes) == 0 {
		return userContextMessage(enriched, endpoint)
	}
	prefixBlock := "[当前轮次上下文]\n" + strings.Join(prefixes, "\n\n")
	if strings.TrimSpace(enriched.Text) != "" {
		enriched.Text = prefixBlock + "\n\n---\n\n" + enriched.Text
	} else {
		enriched.Text = prefixBlock
	}
	return userContextMessage(enriched, endpoint)
}

func indexToolSchemas(schemas []toolSchema) map[string]*toolSchema {
	out := make(map[string]*toolSchema, len(schemas))
	for i := range schemas {
		s := schemas[i]
		out[s.Function.Name] = &s
	}
	return out
}

func (a *Adapter) kernelToolSchemas() []toolSchema {
	return []toolSchema{todoWriteSchema(), subagentSchema()}
}

type turnVerifyState struct {
	editedFiles           map[string]bool
	verifiedAfterLastEdit bool
	verifyNudged          bool
}

func (v *turnVerifyState) observe(toolName, inputJSON string, isErr bool) {
	if v == nil || isErr {
		return
	}
	if isCodeMutationTool(toolName) {
		path := extractEditedFilePath(inputJSON)
		if shouldRequirePostEditVerify(path) {
			if v.editedFiles == nil {
				v.editedFiles = make(map[string]bool)
			}
			v.editedFiles[path] = true
			v.verifiedAfterLastEdit = false
		}
		return
	}
	if toolName == tools.ToolBash {
		cmd := tools.ExtractBashCommand(inputJSON)
		if cmd != "" && !tools.IsSafeReadOnlyBashCommand(cmd) {
			v.verifiedAfterLastEdit = true
		}
	}
}

func (v *turnVerifyState) pendingVerifyFiles() []string {
	if v == nil || v.verifyNudged || v.verifiedAfterLastEdit || len(v.editedFiles) == 0 {
		return nil
	}
	out := make([]string, 0, len(v.editedFiles))
	for p := range v.editedFiles {
		out = append(out, p)
	}
	return out
}

func (a *Adapter) sessionExecutionMode(state *sessionState) string {
	if state == nil {
		return "build"
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return normalizeExecutionMode(state.executionMode)
}

func (a *Adapter) prepareStepMessages(
	ctx context.Context,
	ref agents.SessionRef,
	state *sessionState,
	execMode string,
	directory string,
	endpoint ModelEndpoint,
	messages []contextMessage,
	currentUserMsg contextMessage,
	rebuildMessages func(contextMessage) ([]contextMessage, error),
	enabledPlugins []CoderPlugin,
) ([]contextMessage, []contextMessage, error) {
	reqMessages := append([]contextMessage(nil), messages...)

	// Proactive context compaction when approaching the model context window.
	if shouldCompactProactively(reqMessages, endpoint) {
		keepTokens := contextWindowFor(endpoint) / compactionKeepFraction
		if compacted, cerr := a.tryCompact(ctx, ref, state, directory, endpoint, keepTokens, false, enabledPlugins); cerr == nil && compacted {
			if rebuilt, rerr := rebuildMessages(currentUserMsg); rerr == nil {
				messages = rebuilt
				reqMessages = append([]contextMessage(nil), messages...)
			}
		}
	}

	var tailNotes []string
	if execMode == "plan" {
		tailNotes = append(tailNotes, "[当前执行模式：Plan（只读规划模式）]\n当前回合处于只读规划阶段，系统已禁用写文件（write/edit）与终端命令（bash）。请使用只读工具或 `subagent` 深入调研，用 `todo_write` 锁定约束条件与实施步骤清单，并输出清晰的实施方案（涉及文件、关键取舍与验证计划），等待用户确认并切至 Build 模式后再执行改动。")
	}
	if anchor := a.currentPlanAnchor(state); anchor != "" {
		tailNotes = append(tailNotes, anchor)
	}
	if len(tailNotes) > 0 {
		reqMessages = append(reqMessages, textContextMessage("user", strings.Join(tailNotes, "\n\n")))
	}

	if err := a.hooks.runPrepareContext(ctx, &PrepareContextArgs{
		SessionID: ref.SessionID,
		Directory: directory,
		Endpoint:  endpoint,
		Messages:  &reqMessages,
	}); err != nil {
		return nil, messages, err
	}
	return reqMessages, messages, nil
}

func (a *Adapter) currentPlanAnchor(state *sessionState) string {
	if state == nil {
		return ""
	}
	a.mu.Lock()
	plan := state.plan.clone()
	a.mu.Unlock()
	return formatPlanAnchor(plan)
}

func (a *Adapter) announceToolCall(inst *instance, ref agents.SessionRef, state *sessionState, callID, toolName, inputJSON string, needsApproval bool) {
	inst.publish(agents.NormalizedEvent{
		Type:      agents.EventToolCall,
		SessionID: ref.SessionID,
		Timestamp: a.now(),
		ToolCall: &agents.ToolCallPayload{
			CallID: callID,
			Name:   toolName,
			Input:  json.RawMessage(normalizeToolArguments(inputJSON)),
		},
	})
	a.recordSession(ref, state, func(seq int) ([]TranscriptRecord, error) {
		// The record must use the same id the call event and its result carry,
		// including the generated fallback: recording the raw model id left the
		// replay unable to pair a result with its call.
		return []TranscriptRecord{buildToolCallRecordWithApproval(seq, toolName, callID, json.RawMessage(inputJSON), needsApproval, a.now())}, nil
	})
}

func (a *Adapter) invokeToolWithHooks(
	ctx context.Context,
	inst *instance,
	ref agents.SessionRef,
	state *sessionState,
	endpoint ModelEndpoint,
	toolName string,
	inputJSON string,
	extMeta *ExternalToolDef,
	schemaByName map[string]*toolSchema,
	enabledPlugins []CoderPlugin,
) (string, bool, bool) {
	output, isErr := "", false
	beforeArgs := &BeforeToolCallArgs{
		SessionID: ref.SessionID,
		Directory: inst.directory,
		ToolName:  toolName,
		InputJSON: inputJSON,
		Schema:    schemaByName[toolName],
	}
	if hookErr := a.hooks.runBeforeToolCall(ctx, beforeArgs); hookErr != nil {
		output = fmt.Sprintf("工具参数或前置检查失败：%v", hookErr)
		isErr = true
	} else {
		var executed string
		var execErr error
		if handled, kOut, kErr := a.executeKernelTool(ctx, inst, ref, state, endpoint, toolName, beforeArgs.InputJSON); handled {
			executed, execErr = kOut, kErr
		} else if extMeta != nil && a.externalTools != nil {
			executed, execErr = a.externalTools.CallTool(ctx, inst.directory, ref.SessionID, toolName, beforeArgs.InputJSON)
		} else {
			execCtx := ctx
			if state != nil && state.toolCtx != nil {
				execCtx = tools.WithSessionContext(ctx, state.toolCtx)
			}
			execCtx = tools.WithUserAsker(execCtx, func(askCtx context.Context, args tools.AskUserArgs) (string, error) {
				return a.askUserForm(askCtx, inst, ref, state, args)
			})
			executed, execErr = a.registry.Execute(execCtx, inst.directory, toolName, beforeArgs.InputJSON)
		}
		if execErr != nil && ctx.Err() != nil {
			return "", true, true
		}
		if execErr != nil {
			output = fmt.Sprintf("工具执行失败：%v", execErr)
			isErr = true
		} else {
			output = executed
			if isCodeMutationTool(toolName) {
				if warning := runPostEditCheck(ctx, inst.directory, extractEditedFilePath(beforeArgs.InputJSON)); warning != "" {
					output += warning
				}
			}
		}
	}
	a.hooks.runAfterToolCall(ctx, &AfterToolCallArgs{
		SessionID: ref.SessionID,
		Directory: inst.directory,
		ToolName:  toolName,
		InputJSON: inputJSON,
		Output:    &output,
		IsError:   &isErr,
	})
	if pluginNotes := collectPluginToolNotes(toolName, enabledPlugins); pluginNotes != "" {
		output += "\n\n" + pluginNotes
	}
	output = capToolOutput(state, toolName, output)
	return output, isErr, false
}

const (
	maxToolOutputBytes     = 50 * 1024
	spilledPreviewMaxBytes = 8 * 1024
)

func capToolOutput(state *sessionState, toolName, output string) string {
	if len(output) <= maxToolOutputBytes {
		return output
	}
	switch toolName {
	case toolTodoWrite, "ask_user":
		return output
	}
	if state != nil && state.toolCtx != nil {
		if path, err := state.toolCtx.WriteTempOutput(toolName, output); err == nil && path != "" {
			preview := truncateUTF8Prefix(output, spilledPreviewMaxBytes)
			return fmt.Sprintf("%s\n\n[输出过长（共 %d 字节），完整内容已落盘至 %s；如需细节请使用 read 分段查看]", preview, len(output), path)
		}
	}
	headBytes := 24 * 1024
	tailBytes := 24 * 1024
	head := truncateUTF8Prefix(output, headBytes)
	tail := truncateUTF8Suffix(output, tailBytes)
	omitted := len(output) - len(head) - len(tail)
	if omitted < 0 {
		omitted = 0
	}
	return fmt.Sprintf("%s\n\n... [中间省略 %d 字节（原始输出共 %d 字节）] ...\n\n%s", head, omitted, len(output), tail)
}

func truncateUTF8Prefix(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	i := maxBytes
	for i > 0 && (s[i]&0xC0) == 0x80 {
		i--
	}
	return s[:i]
}

func truncateUTF8Suffix(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && (s[start]&0xC0) == 0x80 {
		start++
	}
	return s[start:]
}

func (a *Adapter) executeKernelTool(
	ctx context.Context,
	inst *instance,
	ref agents.SessionRef,
	state *sessionState,
	endpoint ModelEndpoint,
	toolName string,
	inputJSON string,
) (bool, string, error) {
	switch toolName {
	case toolTodoWrite:
		a.mu.Lock()
		var current *planState
		if state != nil && state.plan != nil {
			current = state.plan.clone()
		}
		a.mu.Unlock()

		next, summary, err := applyTodoWrite(current, inputJSON, a.now())
		if err != nil {
			return true, "", err
		}
		a.mu.Lock()
		if state != nil {
			state.plan = &next
		}
		a.mu.Unlock()
		a.recordSession(ref, state, func(seq int) ([]TranscriptRecord, error) {
			return []TranscriptRecord{buildPlanStateRecord(seq, next, a.now())}, nil
		})
		return true, summary, nil
	case toolSubagent:
		out, err := a.runSubagent(ctx, inst.directory, endpoint, inputJSON)
		return true, out, err
	default:
		return false, "", nil
	}
}

const maxParallelTools = 6

func isParallelSafeTool(toolName string, extMeta *ExternalToolDef) bool {
	if extMeta != nil {
		return false
	}
	switch toolName {
	case tools.ToolRead, tools.ToolLS, tools.ToolFind, tools.ToolGrep, toolSubagent:
		return true
	default:
		return false
	}
}

func (a *Adapter) executeToolBatch(
	ctx context.Context,
	inst *instance,
	ref agents.SessionRef,
	state *sessionState,
	mode string,
	execMode string,
	endpoint ModelEndpoint,
	current *turn,
	messages *[]contextMessage,
	calls []wireToolCall,
	extMap map[string]ExternalToolDef,
	schemaByName map[string]*toolSchema,
	enabledPlugins []CoderPlugin,
	doom *doomLoopTracker,
	verifyState *turnVerifyState,
) toolLoopExit {
	for idx := 0; idx < len(calls); {
		call := calls[idx]
		var extMeta *ExternalToolDef
		if ext, ok := extMap[call.Function.Name]; ok {
			extCopy := ext
			extMeta = &extCopy
		}

		// Collect contiguous pure read-only, non-interactive calls to run concurrently
		// when no custom BeforeToolCall hooks are attached (preserving sequential hook
		// and mid-batch steering semantics when hooks intercept individual calls).
		end := idx + 1
		if len(a.hooks.BeforeToolCall) <= 1 && isParallelSafeTool(call.Function.Name, extMeta) {
			for end < len(calls) && end-idx < maxParallelTools {
				nextName := calls[end].Function.Name
				var nextExt *ExternalToolDef
				if ext, ok := extMap[nextName]; ok {
					extCopy := ext
					nextExt = &extCopy
				}
				if !isParallelSafeTool(nextName, nextExt) {
					break
				}
				end++
			}
		}

		if end-idx == 1 {
			exit, toolFailed := a.executeToolCall(ctx, inst, ref, state, mode, execMode, endpoint, current, messages, call, extMap, schemaByName, enabledPlugins, verifyState)
			if exit == toolLoopExitCancelled {
				return toolLoopExitCancelled
			}
			if doom.observe(call.Function.Name, call.Function.Arguments, toolFailed) {
				*messages = append(*messages, textContextMessage("user",
					fmt.Sprintf("系统提示：你已连续 %d 次使用相同参数调用 %s 且均失败。请停止重复尝试，换一种思路、检查前置条件或直接向用户说明情况并求助。",
						doomLoopFailureThreshold, call.Function.Name)))
			}
			idx++
		} else {
			batch := calls[idx:end]
			if exit := a.executeParallelToolRun(ctx, inst, ref, state, endpoint, messages, batch, schemaByName, enabledPlugins, doom); exit == toolLoopExitCancelled {
				return toolLoopExitCancelled
			}
			idx = end
		}

		if steerMsgs := a.popSteering(state); len(steerMsgs) > 0 {
			for _, skipped := range calls[idx:] {
				a.skipToolCallForSteering(inst, ref, state, messages, skipped)
			}
			a.applySteeringMessages(ctx, inst, ref, state, endpoint, messages, steerMsgs, enabledPlugins)
			break
		}
	}
	return toolLoopExitContinue
}

func (a *Adapter) executeParallelToolRun(
	ctx context.Context,
	inst *instance,
	ref agents.SessionRef,
	state *sessionState,
	endpoint ModelEndpoint,
	messages *[]contextMessage,
	batch []wireToolCall,
	schemaByName map[string]*toolSchema,
	enabledPlugins []CoderPlugin,
	doom *doomLoopTracker,
) toolLoopExit {
	type outcome struct {
		callID    string
		output    string
		isErr     bool
		cancelled bool
	}
	type indexedOutcome struct {
		index int
		res   outcome
	}
	callIDs := make([]string, len(batch))
	for i, call := range batch {
		callID := call.ID
		if callID == "" {
			callID = fmt.Sprintf("call-%d-%d", time.Now().UnixNano(), i)
		}
		callIDs[i] = callID
		// Publish live tool_call events immediately so the UI shows concurrent
		// progress; transcript records are persisted in adjacent call/result pairs
		// below once the batch settles.
		inst.publish(agents.NormalizedEvent{
			Type:      agents.EventToolCall,
			SessionID: ref.SessionID,
			Timestamp: a.now(),
			ToolCall: &agents.ToolCallPayload{
				CallID: callID,
				Name:   call.Function.Name,
				Input:  json.RawMessage(normalizeToolArguments(call.Function.Arguments)),
			},
		})
	}

	results := make([]outcome, len(batch))
	ch := make(chan indexedOutcome, len(batch))
	for i, call := range batch {
		i, call := i, call
		go func() {
			out, isErr, cancelled := a.invokeToolWithHooks(ctx, inst, ref, state, endpoint, call.Function.Name, call.Function.Arguments, nil, schemaByName, enabledPlugins)
			ch <- indexedOutcome{
				index: i,
				res: outcome{
					callID:    callIDs[i],
					output:    out,
					isErr:     isErr,
					cancelled: cancelled,
				},
			}
		}()
	}
	for range batch {
		item := <-ch
		results[item.index] = item.res
	}

	for i, res := range results {
		call := batch[i]
		if res.cancelled || ctx.Err() != nil {
			for j := i; j < len(results); j++ {
				jCall := batch[j]
				jID := callIDs[j]
				a.recordSession(ref, state, func(seq int) ([]TranscriptRecord, error) {
					return []TranscriptRecord{
						buildToolCallRecordWithApproval(seq, jCall.Function.Name, jID, json.RawMessage(jCall.Function.Arguments), false, a.now()),
						buildToolResultRecord(seq+1, jID, "工具调用已中断，未产生结果。", true, a.now()),
					}, nil
				})
				inst.publish(agents.NormalizedEvent{
					Type:      agents.EventToolResult,
					SessionID: ref.SessionID,
					Timestamp: a.now(),
					ToolResult: &agents.ToolResultPayload{
						CallID:  jID,
						Output:  "工具调用已中断，未产生结果。",
						IsError: true,
					},
				})
			}
			return toolLoopExitCancelled
		}
		a.recordSession(ref, state, func(seq int) ([]TranscriptRecord, error) {
			return []TranscriptRecord{
				buildToolCallRecordWithApproval(seq, call.Function.Name, res.callID, json.RawMessage(call.Function.Arguments), false, a.now()),
				buildToolResultRecord(seq+1, res.callID, res.output, res.isErr, a.now()),
			}, nil
		})
		inst.publish(agents.NormalizedEvent{
			Type:      agents.EventToolResult,
			SessionID: ref.SessionID,
			Timestamp: a.now(),
			ToolResult: &agents.ToolResultPayload{
				CallID:  res.callID,
				Output:  res.output,
				IsError: res.isErr,
			},
		})
		*messages = append(*messages, contextMessage{
			Role:       "tool",
			Text:       res.output,
			ToolCallID: res.callID,
			ToolName:   call.Function.Name,
			ToolArgs:   call.Function.Arguments,
		})
		if doom.observe(call.Function.Name, call.Function.Arguments, res.isErr) {
			*messages = append(*messages, textContextMessage("user",
				fmt.Sprintf("系统提示：你已连续 %d 次使用相同参数调用 %s 且均失败。请停止重复尝试，换一种思路、检查前置条件或直接向用户说明情况并求助。",
					doomLoopFailureThreshold, call.Function.Name)))
		}
	}
	return toolLoopExitContinue
}

func (a *Adapter) tryCompact(
	ctx context.Context,
	ref agents.SessionRef,
	state *sessionState,
	directory string,
	endpoint ModelEndpoint,
	keepTokens int,
	force bool,
	plugins []CoderPlugin,
) (bool, error) {
	records, err := a.loadTranscriptRecords(ctx, ref.SessionID)
	if err != nil {
		return false, err
	}
	var extraPrompt string
	if herr := a.hooks.runBeforeCompact(ctx, &BeforeCompactArgs{
		SessionID:   ref.SessionID,
		Directory:   directory,
		Endpoint:    endpoint,
		Records:     records,
		ExtraPrompt: &extraPrompt,
	}); herr != nil {
		return false, herr
	}
	var pluginParts []string
	if strings.TrimSpace(extraPrompt) != "" {
		pluginParts = append(pluginParts, strings.TrimSpace(extraPrompt))
	}
	for _, p := range plugins {
		if prompt := p.BeforeCompact.activePrompt(); prompt != "" {
			pluginParts = append(pluginParts, fmt.Sprintf("[%s] %s", p.Name, prompt))
		}
	}
	_, compacted, err := a.compactTranscript(ctx, ref, state, endpoint, keepTokens, force, strings.Join(pluginParts, "\n"))
	return compacted, err
}

func (a *Adapter) streamWithRetry(
	ctx context.Context,
	endpoint ModelEndpoint,
	messages []contextMessage,
	schemas []toolSchema,
	onDelta func(streamDelta),
) (*assistantResult, error) {
	const maxAttempts = 3
	baseDelay := a.retryBaseDelay
	if baseDelay <= 0 {
		baseDelay = 200 * time.Millisecond
	}
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			delay := baseDelay << (attempt - 1)
			if !sleepWithContext(ctx, delay) {
				return nil, ctx.Err()
			}
		}
		res, err := a.completions.streamChat(ctx, endpoint, messages, schemas, onDelta)
		if err == nil {
			return res, nil
		}
		lastErr = err
		if ctx.Err() != nil || !isRetryableStreamError(err) {
			return nil, err
		}
	}
	return nil, lastErr
}

func (a *Adapter) popSteering(state *sessionState) []agents.SendMessageRequest {
	if state == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(state.steering) == 0 {
		return nil
	}
	out := make([]agents.SendMessageRequest, len(state.steering))
	copy(out, state.steering)
	state.steering = nil
	return out
}

func (a *Adapter) skipToolCallForSteering(
	inst *instance,
	ref agents.SessionRef,
	state *sessionState,
	messages *[]contextMessage,
	call wireToolCall,
) {
	callID := call.ID
	if callID == "" {
		callID = fmt.Sprintf("call-%d", time.Now().UnixNano())
	}
	a.announceToolCall(inst, ref, state, callID, call.Function.Name, call.Function.Arguments, false)
	const skippedMsg = "因用户发送了新的插队纠偏指令，已跳过本次工具执行。"
	a.publishToolResult(inst, ref, state, callID, skippedMsg, true)
	*messages = append(*messages, contextMessage{
		Role:       "tool",
		Text:       skippedMsg,
		ToolCallID: callID,
		ToolName:   call.Function.Name,
		ToolArgs:   call.Function.Arguments,
	})
}

func (a *Adapter) applySteeringMessages(
	ctx context.Context,
	inst *instance,
	ref agents.SessionRef,
	state *sessionState,
	endpoint ModelEndpoint,
	messages *[]contextMessage,
	steerings []agents.SendMessageRequest,
	plugins []CoderPlugin,
) {
	for _, steer := range steerings {
		now := a.now()
		enrichedMsg := a.buildTurnUserMessage(ctx, ref.SessionID, inst.directory, steer, endpoint, plugins)
		a.recordSession(ref, state, func(seq int) ([]TranscriptRecord, error) {
			return []TranscriptRecord{buildUserRecordWithContext(seq, steer, enrichedMsg.Text, now)}, nil
		})
		inst.publish(agents.NormalizedEvent{
			Type:      agents.EventMessage,
			SessionID: ref.SessionID,
			Timestamp: now,
			Message:   &agents.MessagePayload{Role: "user", Text: steer.Text, Images: steer.Images, Final: true},
		})
		*messages = append(*messages, enrichedMsg)
	}
}

func logStepUsage(sessionID, role string, step int, model string, usage *llm.StreamUsage, elapsed time.Duration) {
	promptTokens, completionTokens, cachedTokens := 0, 0, 0
	hitRate := 0.0
	if usage != nil {
		promptTokens = usage.PromptTokens
		completionTokens = usage.CompletionTokens
		cachedTokens = usage.CachedTokens
		if promptTokens > 0 {
			hitRate = float64(cachedTokens) / float64(promptTokens)
		}
	}
	log.Printf("[builtin/usage] session_id=%s role=%s step=%d model=%s prompt_tokens=%d cached_tokens=%d cache_hit_rate=%.3f completion_tokens=%d duration_ms=%d",
		sessionID, role, step, model, promptTokens, cachedTokens, hitRate, completionTokens, elapsed.Milliseconds())
}

func collectPluginToolNotes(toolName string, plugins []CoderPlugin) string {
	var notes []string
	for _, p := range plugins {
		if p.BeforeToolCall.matchesTool(toolName) {
			if prompt := p.BeforeToolCall.activePrompt(); prompt != "" {
				notes = append(notes, fmt.Sprintf("[Plugin 前置提示 - %s]\n%s", p.Name, prompt))
			}
		}
		if p.AfterToolCall.matchesTool(toolName) {
			if prompt := p.AfterToolCall.activePrompt(); prompt != "" {
				notes = append(notes, fmt.Sprintf("[Plugin 工具后提示 - %s]\n%s", p.Name, prompt))
			}
		}
	}
	return strings.Join(notes, "\n\n")
}

func (a *Adapter) collectBeforeTurnEndPrompt(
	ctx context.Context,
	sessionID string,
	directory string,
	turnID string,
	state *sessionState,
	execMode string,
	verifyState *turnVerifyState,
	assistantText string,
	plugins []CoderPlugin,
	firedEndPlugins map[string]bool,
	endHookFired *bool,
) string {
	var prompts []string
	if execMode != "plan" {
		if pendingFiles := verifyState.pendingVerifyFiles(); len(pendingFiles) > 0 {
			verifyState.verifyNudged = true
			prompts = append(prompts, fmt.Sprintf("系统提示：你在本回合修改了代码文件（%s），但之后尚未运行编译、类型检查或测试命令进行验证。请先通过 `bash` 运行最小范围的关联验证命令（若受环境限制无法验证则如实说明），再输出最终结案汇报。", strings.Join(pendingFiles, "、")))
		}
	}
	if endHookFired != nil && !*endHookFired {
		var hookPrompt string
		if err := a.hooks.runBeforeTurnEnd(ctx, &BeforeTurnEndArgs{
			SessionID:     sessionID,
			Directory:     directory,
			TurnID:        turnID,
			AssistantText: assistantText,
			InjectPrompt:  &hookPrompt,
		}); err == nil && strings.TrimSpace(hookPrompt) != "" {
			*endHookFired = true
			prompts = append(prompts, strings.TrimSpace(hookPrompt))
		}
	}
	for _, p := range plugins {
		if firedEndPlugins[p.ID] {
			continue
		}
		if prompt := p.BeforeTurnEnd.activePrompt(); prompt != "" {
			firedEndPlugins[p.ID] = true
			prompts = append(prompts, fmt.Sprintf("[Plugin 回合结束前自检 - %s]\n%s", p.Name, prompt))
		}
	}
	if len(prompts) == 0 {
		return ""
	}
	return strings.Join(prompts, "\n\n")
}
