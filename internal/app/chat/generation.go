package chat

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"devplatform/internal/app/modelconfig"
	"devplatform/internal/core/agentloop"
	"devplatform/internal/core/textutil"
)

func (s *Service) startGeneration(ctx context.Context, run *runState, chat Chat, model modelconfig.ResolvedModel, firstUserText string) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runGeneration(ctx, run, chat, model, firstUserText)
	}()
}

func (s *Service) runGeneration(ctx context.Context, run *runState, chat Chat, model modelconfig.ResolvedModel, firstUserText string) {
	request, activeExecutor, scope, lastUserText, err := s.prepareGeneration(ctx, chat, run.assistantID, model)
	if err != nil {
		s.finishRun(run, chat, StatusFailed, OutcomeFailed, "generation_failed", err.Error(),
			&runView{AssistantID: run.assistantID})
		return
	}

	maxSteps := 5
	if s.defaultMaxSteps != nil {
		if d := s.defaultMaxSteps(); d > 0 {
			maxSteps = d
		} else if d < 0 {
			maxSteps = 100
		}
	}
	if len(request.Tools) > 0 {
		if group, err := s.repo.GetGroup(chat.GroupID); err == nil && group.MaxToolSteps > 0 {
			maxSteps = group.MaxToolSteps
		}
	}

	loopCtx := ctx
	if s.toolPolicyResolver != nil {
		if policy, ok := s.toolPolicyResolver(chat.ID); ok {
			if policy.DisableTools {
				activeExecutor = nil
			} else if policy.Executor != nil {
				activeExecutor = policy.Executor
			}
			if policy.MaxSteps > 0 {
				maxSteps = policy.MaxSteps
			} else if policy.MaxSteps < 0 {
				maxSteps = 100
			}
			if policy.WrapContext != nil {
				loopCtx = policy.WrapContext(loopCtx)
			}
		}
	}

	// Adapt to unified agentloop runner
	loopCompleter := NewAgentLoopCompleter(s.completer)
	var loopRegistry agentloop.Registry
	if activeExecutor != nil && len(request.Tools) > 0 {
		loopRegistry = NewToolExecutorRegistry(activeExecutor)
	}

	runner := agentloop.NewRunner(loopCompleter, loopRegistry)

	// Convert base messages for agentloop
	loopMessages := make([]agentloop.CompletionMessage, 0, len(request.Messages))
	for _, m := range request.Messages {
		var loopImages []agentloop.ImageAttachment
		if len(m.Images) > 0 {
			loopImages = make([]agentloop.ImageAttachment, 0, len(m.Images))
			for _, img := range m.Images {
				loopImages = append(loopImages, agentloop.ImageAttachment{
					ID:        img.ID,
					Name:      img.Name,
					MediaType: img.MediaType,
					Data:      img.Data,
					Size:      img.Size,
				})
			}
		}
		loopMessages = append(loopMessages, agentloop.CompletionMessage{
			Role:       m.Role,
			Text:       m.Text,
			ToolCallID: m.ToolCallID,
			Images:     loopImages,
		})
	}

	loopReq := agentloop.CompletionRequest{
		BaseURL:  request.BaseURL,
		APIKey:   request.APIKey,
		Model:    request.Model,
		Messages: loopMessages,
	}

	_, streamErr := runner.Run(loopCtx, loopReq, agentloop.LoopOptions{
		MaxSteps:   maxSteps,
		ForceFinal: true,
		OnDelta: func(delta agentloop.CompletionDelta) {
			if delta.Usage != nil {
				s.manager.setUsage(run, &Usage{
					Input:  delta.Usage.PromptTokens,
					Output: delta.Usage.CompletionTokens,
				})
			}
			if delta.Text != "" || delta.Reasoning != "" {
				s.manager.emitDelta(run, delta.Text, delta.Reasoning)
			}
		},
	})

	status, outcome, code, detail := classifyStreamError(ctx, streamErr)
	view := s.manager.view(run)
	if view == nil {
		view = &runView{AssistantID: run.assistantID}
	}
	autoTitle := status == StatusComplete && firstUserText != "" && chat.Title == fallbackTitle(firstUserText)
	s.finishRun(run, chat, status, outcome, code, detail, view)
	if status == StatusComplete && s.memoryHook != nil && scopeHasMemory(scope) {
		s.memoryHook.OnTurnCompleted(chat.ID, lastUserText, view.Text)
	}
	if autoTitle {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.generateTitle(chat.ID, firstUserText, fallbackTitle(firstUserText))
		}()
	}
}

func classifyStreamError(ctx context.Context, err error) (status, outcome, code, detail string) {
	if err == nil {
		return StatusComplete, OutcomeCompleted, "", ""
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(ctxErr, context.DeadlineExceeded) {
			return StatusFailed, OutcomeFailed, "generation_timeout", "生成超时，可重新生成。"
		}
		return StatusCancelled, OutcomeCancelled, "", ""
	}
	if errors.Is(err, ErrUpstreamUnreachable) {
		return StatusFailed, OutcomeFailed, "upstream_unreachable", err.Error()
	}
	if errors.Is(err, ErrUpstreamError) {
		return StatusFailed, OutcomeFailed, "upstream_error", err.Error()
	}
	return StatusFailed, OutcomeFailed, "upstream_error", err.Error()
}

func (s *Service) finishRun(run *runState, chat Chat, status, outcome, code, detail string, view *runView) {
	now := time.Now().UTC()
	createdAt := now
	if existing, err := s.repo.GetMessage(chat.ID, run.assistantID); err == nil {
		createdAt = existing.CreatedAt
	}
	final := Message{
		ID:        run.assistantID,
		ChatID:    chat.ID,
		Role:      RoleAssistant,
		Text:      view.Text,
		Reasoning: view.Reasoning,
		Status:    status,
		ModelID:   chat.ModelID,
		ModelName: chat.ModelName,
		Usage:     view.Usage,
		ErrorCode: code,
		Error:     detail,
		CreatedAt: createdAt,
		UpdatedAt: now,
	}
	if err := s.repo.UpdateMessage(&final); err != nil {
		log.Printf("chat: persist final message %d: %v", final.ID, err)
	}
	// The conversation may have been renamed or switched to another model while
	// this answer streamed. Re-read it so finishing a turn never overwrites a
	// concurrent change; the message keeps the model that actually produced it.
	current := chat
	if latest, err := s.repo.GetChat(chat.ID); err == nil {
		current = latest
	}
	current.UpdatedAt = now
	current.Running = false
	if err := s.repo.TouchChat(chat.ID); err != nil {
		log.Printf("chat: touch chat %d after generation: %v", chat.ID, err)
	}
	s.manager.finishAndPublish(run,
		Event{ChatID: chat.ID, Timestamp: now, Type: EventMessageUpdate, Message: &final},
		Event{ChatID: chat.ID, Timestamp: now, Type: EventTurn, Turn: &Turn{Phase: TurnEnded, Outcome: outcome}},
		Event{ChatID: chat.ID, Timestamp: now, Type: EventConversation, Conversation: &current},
	)
}

func (s *Service) completionRequest(chatID, assistantID uint, model modelconfig.ResolvedModel) (CompletionRequest, error) {
	req, _, _, _, err := s.prepareGeneration(context.Background(), Chat{ID: chatID}, assistantID, model)
	return req, err
}

func (s *Service) prepareGeneration(ctx context.Context, chatRef Chat, assistantID uint, model modelconfig.ResolvedModel) (CompletionRequest, ToolExecutor, ToolScope, string, error) {
	chat, err := s.repo.GetChat(chatRef.ID)
	if err != nil {
		return CompletionRequest{}, nil, ToolScope{}, "", err
	}
	messages, err := s.repo.ListMessages(chat.ID)
	if err != nil {
		return CompletionRequest{}, nil, ToolScope{}, "", err
	}

	var scope ToolScope
	if chat.GroupID != 0 {
		if group, gErr := s.repo.GetGroup(chat.GroupID); gErr == nil {
			scope.EnablePlatformTools = group.EnablePlatformTools
			scope.EnableMCP = group.EnableMCP
			scope.EnabledMCPServers = append([]string(nil), group.EnabledMCPServers...)
		}
	}
	if s.platformToolsGate != nil && !s.platformToolsGate() {
		scope.EnablePlatformTools = false
	}

	var (
		policy    ToolPolicy
		hasPolicy bool
	)
	if s.toolPolicyResolver != nil {
		policy, hasPolicy = s.toolPolicyResolver(chat.ID)
	}
	if hasPolicy {
		if policy.DisableTools {
			scope.EnablePlatformTools = false
			scope.EnableMCP = false
			scope.EnabledMCPServers = nil
		} else if policy.OverrideEnableMCP != nil {
			scope.EnableMCP = *policy.OverrideEnableMCP
			scope.EnabledMCPServers = append([]string(nil), policy.OverrideMCPServers...)
		}
	}

	lastUserText := ""
	if lastUser, ok := lastUserMessage(messages); ok {
		lastUserText = lastUser.Text
	}

	out := make([]CompletionMessage, 0, len(messages)+1)
	systemPromptText := chat.SystemPrompt
	if chat.PromptID > 0 && s.promptReader != nil {
		if p, err := s.promptReader.Get(chat.PromptID); err == nil && strings.TrimSpace(p.Content) != "" {
			systemPromptText = p.Content
		}
	}
	if hasPolicy && strings.TrimSpace(policy.ExtraSystemPrompt) != "" {
		if strings.TrimSpace(systemPromptText) == "" {
			systemPromptText = strings.TrimSpace(policy.ExtraSystemPrompt)
		} else {
			systemPromptText = strings.TrimSpace(systemPromptText) + "\n\n" + strings.TrimSpace(policy.ExtraSystemPrompt)
		}
	}
	if s.memoryHook != nil && scopeHasMemory(scope) && strings.TrimSpace(lastUserText) != "" {
		if recalled, rErr := s.memoryHook.RecallContext(ctx, lastUserText); rErr == nil && strings.TrimSpace(recalled) != "" {
			if strings.TrimSpace(systemPromptText) == "" {
				systemPromptText = strings.TrimSpace(recalled)
			} else {
				systemPromptText = strings.TrimSpace(systemPromptText) + "\n\n" + strings.TrimSpace(recalled)
			}
		}
	}
	if strings.TrimSpace(systemPromptText) != "" {
		out = append(out, CompletionMessage{
			Role: "system",
			Text: strings.TrimSpace(systemPromptText),
		})
	}
	for _, message := range messages {
		if message.ID == assistantID {
			continue
		}
		if message.Role == RoleAssistant {
			if message.Status != StatusComplete || strings.TrimSpace(message.Text) == "" {
				continue
			}
		}
		msgText := message.Text
		if message.LLMContent != "" {
			msgText = message.LLMContent
		}
		if strings.TrimSpace(msgText) == "" && len(message.Images) == 0 {
			continue
		}
		out = append(out, CompletionMessage{Role: message.Role, Text: msgText, Images: message.Images})
	}

	var activeExecutor ToolExecutor
	if !(hasPolicy && policy.DisableTools) {
		if hasPolicy && policy.Executor != nil {
			activeExecutor = policy.Executor
		} else if s.scopedToolBuilder != nil {
			activeExecutor = s.scopedToolBuilder.BuildExecutor(ctx, scope, s.toolExecutor)
		} else if scope.EnablePlatformTools && s.toolExecutor != nil {
			activeExecutor = s.toolExecutor
		}
	}
	var tools []ToolDefinition
	if activeExecutor != nil {
		tools = activeExecutor.Definitions()
	}
	return CompletionRequest{
		BaseURL:  model.BaseURL,
		APIKey:   model.APIKey,
		Model:    model.ModelID,
		Messages: out,
		Tools:    tools,
	}, activeExecutor, scope, lastUserText, nil
}

func scopeHasMemory(scope ToolScope) bool {
	if !scope.EnableMCP {
		return false
	}
	for _, slug := range scope.EnabledMCPServers {
		if strings.TrimSpace(slug) == "memory" {
			return true
		}
	}
	return false
}

func (s *Service) generateTitle(chatID uint, source, fallback string) {
	ctx, cancel := context.WithTimeout(s.baseCtx, titleGenerationTimeout)
	defer cancel()

	chat, err := s.repo.GetChat(chatID)
	if err != nil || chat.Title != fallback {
		return
	}
	// The title prompt only needs the opening of a long first message; sending
	// the whole transcript would spend tokens for no extra signal.
	source = textutil.DeriveTitleLimit(source, 500)
	if source == "" {
		return
	}
	model, err := s.models.ResolveModel(chat.ModelID)
	if err != nil {
		return
	}
	title, _, err := s.completer.Complete(ctx, CompletionRequest{
		BaseURL: model.BaseURL,
		APIKey:  model.APIKey,
		Model:   model.ModelID,
		Messages: []CompletionMessage{
			{Role: "system", Text: "你是一个对话标题生成器。请用不超过 20 个汉字概括用户消息，只输出标题本身，不要引号、句号或解释。"},
			{Role: "user", Text: source},
		},
	}, 32)
	if err != nil {
		return
	}
	title = sanitizeGeneratedTitle(title)
	if title == "" || title == fallback {
		return
	}
	chat, err = s.repo.GetChat(chatID)
	if err != nil || chat.Title != fallback {
		return
	}
	applied, err := s.repo.UpdateChatTitleIf(chatID, fallback, title)
	if err != nil || !applied {
		return
	}
	chat.Title = title
	chat.UpdatedAt = time.Now().UTC()
	chat.Running = s.manager.running(chat.ID)
	s.manager.broadcast(chat.ID, Event{
		ChatID:       chat.ID,
		Timestamp:    time.Now().UTC(),
		Type:         EventConversation,
		Conversation: &chat,
	})
}

func (s *Service) resolveModel(id uint) (modelconfig.ResolvedModel, error) {
	if id == 0 || s.models == nil {
		return modelconfig.ResolvedModel{}, ErrModelUnavailable
	}
	model, err := s.models.ResolveModel(id)
	if err != nil {
		return modelconfig.ResolvedModel{}, fmt.Errorf("%w: %v", ErrModelUnavailable, err)
	}
	return model, nil
}

