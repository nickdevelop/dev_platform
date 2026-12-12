package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	// ephemeralStreamTimeout bounds one stateless prompt-polish generation so a
	// slow reasoning model is not cut off by the server's 60s WriteTimeout while
	// still preventing indefinitely wedged requests.
	ephemeralStreamTimeout = 5 * time.Minute
	ephemeralWriteTimeout  = 30 * time.Second
)

// 润色请求的首条用户消息模板：把原始草稿包进 <raw_prompt>，带上会话上下文时
// 先给出 <conversation_context> 隔离块并声明「只作背景、不作答案」。
const (
	polishPromptWithContext = "以下是主会话的上下文背景（仅用于理解指代词与任务背景，请勿回答其中的问题，也不要将上下文内容大段抄入最终结果）：\n" +
		"<conversation_context>\n%s\n</conversation_context>\n\n" +
		"请结合上述背景，优化 <raw_prompt> 标签内的原始指令：\n" +
		"<raw_prompt>\n%s\n</raw_prompt>"

	polishPromptPlain = "请优化 <raw_prompt> 标签内的原始指令：\n" +
		"<raw_prompt>\n%s\n</raw_prompt>"
)

// EphemeralMessage represents a single turn in a stateless ephemeral chat request.
type EphemeralMessage struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// EphemeralStreamInput configures a stateless streaming completion bound to the
// built-in prompt-polish assistant without persisting any chat or message rows.
type EphemeralStreamInput struct {
	GroupID  uint               `json:"groupId,omitempty"`
	Messages []EphemeralMessage `json:"messages"`
	// Context 为可选的主会话背景摘要；非空时后端在首条 user 消息前插入
	// <conversation_context> 块，并把原始草稿包进 <raw_prompt>。
	Context string `json:"context,omitempty"`
}

func (s *Service) prepareEphemeralRequest(input EphemeralStreamInput) (CompletionRequest, error) {
	if len(input.Messages) == 0 {
		return CompletionRequest{}, ErrInvalidMessage
	}
	if s.promptPolishEnabled != nil && !s.promptPolishEnabled() {
		return CompletionRequest{}, ErrPromptPolishDisabled
	}

	userMessages := make([]CompletionMessage, 0, len(input.Messages))
	for _, msg := range input.Messages {
		text := strings.TrimSpace(msg.Text)
		if text == "" {
			return CompletionRequest{}, ErrInvalidMessage
		}
		switch msg.Role {
		case RoleUser, RoleAssistant:
			userMessages = append(userMessages, CompletionMessage{
				Role: msg.Role,
				Text: text,
			})
		default:
			return CompletionRequest{}, ErrInvalidMessage
		}
	}

	group, err := s.EnsurePromptPolishGroup()
	if err != nil {
		return CompletionRequest{}, err
	}

	systemPrompt := group.SystemPrompt
	if group.PromptID > 0 && s.promptReader != nil {
		if p, err := s.promptReader.Get(group.PromptID); err == nil && strings.TrimSpace(p.Content) != "" {
			systemPrompt = p.Content
		}
	}

	model, err := s.resolveModel(group.DefaultModelID)
	if err != nil {
		return CompletionRequest{}, err
	}

	messages := make([]CompletionMessage, 0, len(userMessages)+1)
	if strings.TrimSpace(systemPrompt) != "" {
		messages = append(messages, CompletionMessage{
			Role: "system",
			Text: systemPrompt,
		})
	}
	if len(userMessages) > 0 {
		if trimmedCtx := strings.TrimSpace(input.Context); trimmedCtx != "" {
			userMessages[0].Text = fmt.Sprintf(polishPromptWithContext, trimmedCtx, userMessages[0].Text)
		} else {
			userMessages[0].Text = fmt.Sprintf(polishPromptPlain, userMessages[0].Text)
		}
	}
	messages = append(messages, userMessages...)

	return CompletionRequest{
		BaseURL:  model.BaseURL,
		APIKey:   model.APIKey,
		Model:    model.ModelID,
		Messages: messages,
	}, nil
}

// StreamEphemeral runs a stateless streaming completion using the target
// assistant's configured model and system prompt without persisting history.
func (s *Service) StreamEphemeral(
	ctx context.Context,
	input EphemeralStreamInput,
	onDelta func(CompletionDelta) error,
) error {
	req, err := s.prepareEphemeralRequest(input)
	if err != nil {
		return err
	}
	return s.completer.Stream(ctx, req, onDelta)
}

type ephemeralSSEChunk struct {
	Text  string `json:"text,omitempty"`
	Done  bool   `json:"done,omitempty"`
	Error string `json:"error,omitempty"`
}

func writeEphemeralSSE(w http.ResponseWriter, flusher http.Flusher, rc *http.ResponseController, chunk ephemeralSSEChunk) error {
	data, err := json.Marshal(chunk)
	if err != nil {
		return err
	}
	if rc != nil {
		_ = rc.SetWriteDeadline(time.Now().Add(ephemeralWriteTimeout))
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
		return err
	}
	if flusher != nil {
		flusher.Flush()
	}
	return nil
}

func (s *Service) handleEphemeralStream(c *gin.Context) {
	var input EphemeralStreamInput
	if err := c.ShouldBindJSON(&input); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_request")
		return
	}

	req, err := s.prepareEphemeralRequest(input)
	if err != nil {
		respondServiceError(c, err)
		return
	}

	w := c.Writer
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}

	streamCtx, cancel := context.WithTimeout(c.Request.Context(), ephemeralStreamTimeout)
	defer cancel()

	err = s.completer.Stream(streamCtx, req, func(delta CompletionDelta) error {
		if delta.Text == "" {
			return nil
		}
		return writeEphemeralSSE(w, flusher, rc, ephemeralSSEChunk{Text: delta.Text})
	})
	if err != nil {
		if c.Request.Context().Err() == nil {
			msg := err.Error()
			if errors.Is(err, context.DeadlineExceeded) && errors.Is(streamCtx.Err(), context.DeadlineExceeded) {
				msg = "generation_timeout"
			}
			_ = writeEphemeralSSE(w, flusher, rc, ephemeralSSEChunk{Error: msg})
		}
		return
	}

	_ = writeEphemeralSSE(w, flusher, rc, ephemeralSSEChunk{Done: true})
}
