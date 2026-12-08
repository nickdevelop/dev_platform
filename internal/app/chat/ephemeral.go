package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// EphemeralMessage represents a single turn in a stateless ephemeral chat request.
type EphemeralMessage struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// EphemeralStreamInput configures a stateless streaming completion bound to an
// existing assistant (chat group) without persisting any chat or message rows.
type EphemeralStreamInput struct {
	GroupID  uint               `json:"groupId"`
	Messages []EphemeralMessage `json:"messages"`
}

func (s *Service) prepareEphemeralRequest(input EphemeralStreamInput) (CompletionRequest, error) {
	if input.GroupID == 0 || len(input.Messages) == 0 {
		return CompletionRequest{}, ErrInvalidMessage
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

	group, err := s.repo.GetGroup(input.GroupID)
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

func writeEphemeralSSE(w http.ResponseWriter, flusher http.Flusher, chunk ephemeralSSEChunk) error {
	data, err := json.Marshal(chunk)
	if err != nil {
		return err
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
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}

	err = s.completer.Stream(c.Request.Context(), req, func(delta CompletionDelta) error {
		if delta.Text == "" {
			return nil
		}
		return writeEphemeralSSE(w, flusher, ephemeralSSEChunk{Text: delta.Text})
	})
	if err != nil {
		if c.Request.Context().Err() == nil {
			_ = writeEphemeralSSE(w, flusher, ephemeralSSEChunk{Error: err.Error()})
		}
		return
	}

	_ = writeEphemeralSSE(w, flusher, ephemeralSSEChunk{Done: true})
}
