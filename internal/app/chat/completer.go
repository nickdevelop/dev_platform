package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"devplatform/internal/core/llm"
)

// Upstream failures are classified so the service can persist a stable code
// while keeping the human-readable detail useful and redacted.
var (
	ErrUpstreamUnreachable = errors.New("chat: upstream unreachable")
	ErrUpstreamError       = errors.New("chat: upstream error")
)

// CompletionMessage is one role/content pair sent upstream.
type CompletionMessage struct {
	Role       string
	Text       string
	Images     []ImageAttachment
	ToolCallID string
	ToolCalls  []ToolCall
}

// CompletionRequest is one OpenAI-compatible chat completion request.
type CompletionRequest struct {
	BaseURL  string
	APIKey   string
	Model    string
	Messages []CompletionMessage
	Tools    []ToolDefinition
}

// CompletionDelta is one increment reported by the upstream stream.
type CompletionDelta struct {
	Text      string
	Reasoning string
	Usage     *Usage
	ToolCalls []ToolCall
}

// Completer is the upstream chat transport. Tests inject a fake; production
// uses the OpenAI-compatible implementation below.
type Completer interface {
	Stream(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error
	Complete(ctx context.Context, req CompletionRequest, maxTokens int) (string, *Usage, error)
}

// OpenAICompleter calls the OpenAI-compatible /chat/completions endpoint.
type OpenAICompleter struct {
	client *http.Client
}

// NewOpenAICompleter builds the production upstream client. It deliberately
// has no overall Timeout: a long generation is bounded by the caller's
// context, while connection establishment and response headers are bounded.
func NewOpenAICompleter() *OpenAICompleter {
	return &OpenAICompleter{client: llm.NewStreamingHTTPClient()}
}

type upstreamMessage struct {
	Role       string             `json:"role"`
	Content    any                `json:"content,omitempty"`
	ToolCallID string             `json:"tool_call_id,omitempty"`
	ToolCalls  []upstreamToolCall `json:"tool_calls,omitempty"`
}

type upstreamToolCall struct {
	Index    *int                 `json:"index,omitempty"`
	ID       string               `json:"id,omitempty"`
	Type     string               `json:"type,omitempty"`
	Function upstreamToolFunction `json:"function"`
}

type upstreamToolFunction struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type upstreamContentPart struct {
	Type     string            `json:"type"`
	Text     string            `json:"text,omitempty"`
	ImageURL *upstreamImageURL `json:"image_url,omitempty"`
}

type upstreamImageURL struct {
	URL string `json:"url"`
}

type upstreamRequest struct {
	Model      string            `json:"model"`
	Messages   []upstreamMessage `json:"messages"`
	Stream     bool              `json:"stream"`
	MaxTokens  int               `json:"max_tokens,omitempty"`
	Tools      []ToolDefinition  `json:"tools,omitempty"`
	ToolChoice any               `json:"tool_choice,omitempty"`
}

// Stream sends one streaming completion and invokes onDelta for every chunk.
// A context cancellation is returned as ctx.Err(), which the service maps to a
// cancelled turn. Errors never contain the API key: both the exact secret and
// credential-shaped text are redacted.
func (c *OpenAICompleter) Stream(ctx context.Context, req CompletionRequest, onDelta func(CompletionDelta) error) error {
	body, err := buildRequest(req, true, 0)
	if err != nil {
		return err
	}
	if onDelta == nil {
		onDelta = func(CompletionDelta) error { return nil }
	}

	var acc llm.ToolCallAccumulator
	err = llm.StreamChatCompletions(
		ctx,
		c.client,
		req.BaseURL,
		req.APIKey,
		body,
		llm.StreamOptions{},
		func(chunk llm.StreamChunk) error {
			if chunk.FromFallback {
				delta := toCompletionDelta(chunk)
				if delta.Text != "" || delta.Reasoning != "" || delta.Usage != nil || len(delta.ToolCalls) > 0 {
					return onDelta(delta)
				}
				return nil
			}
			acc.Add(chunk.ToolCalls)
			delta := CompletionDelta{
				Text:      chunk.Text,
				Reasoning: chunk.Reasoning,
			}
			if chunk.Usage != nil {
				delta.Usage = &Usage{Input: chunk.Usage.PromptTokens, Output: chunk.Usage.CompletionTokens}
			}
			if delta.Text != "" || delta.Reasoning != "" || delta.Usage != nil {
				return onDelta(delta)
			}
			return nil
		},
	)
	if err != nil {
		return mapLLMError(err)
	}

	if calls := acc.Drain(); len(calls) > 0 {
		out := make([]ToolCall, 0, len(calls))
		for _, tc := range calls {
			out = append(out, ToolCall{
				Index:     tc.Index,
				ID:        tc.ID,
				Type:      tc.Type,
				Name:      tc.Name,
				Arguments: tc.Arguments,
			})
		}
		return onDelta(CompletionDelta{ToolCalls: out})
	}
	return nil
}

// Complete sends one non-streaming completion, used for automatic titles.
func (c *OpenAICompleter) Complete(ctx context.Context, req CompletionRequest, maxTokens int) (string, *Usage, error) {
	uReq, err := buildUpstreamRequest(req, false, maxTokens)
	if err != nil {
		return "", nil, err
	}
	payload, err := llm.PostJSON(ctx, c.client, req.BaseURL, req.APIKey, "/chat/completions", uReq, 4<<20)
	if err != nil {
		return "", nil, mapLLMError(err)
	}
	chunk, err := llm.ParseCompletionDocument(string(payload))
	if err != nil {
		return "", nil, mapLLMError(err)
	}
	delta := toCompletionDelta(chunk)
	return delta.Text, delta.Usage, nil
}

func toCompletionDelta(chunk llm.StreamChunk) CompletionDelta {
	delta := CompletionDelta{
		Text:      chunk.Text,
		Reasoning: chunk.Reasoning,
	}
	if chunk.Usage != nil {
		delta.Usage = &Usage{Input: chunk.Usage.PromptTokens, Output: chunk.Usage.CompletionTokens}
	}
	for _, tc := range chunk.ToolCalls {
		delta.ToolCalls = append(delta.ToolCalls, ToolCall{
			Index:     tc.Index,
			ID:        tc.ID,
			Type:      tc.Type,
			Name:      tc.Name,
			Arguments: tc.Arguments,
		})
	}
	return delta
}

func mapLLMError(err error) error {
	switch {
	case errors.Is(err, llm.ErrUpstreamUnreachable), errors.Is(err, llm.ErrInvalidBaseURL):
		return fmt.Errorf("%w: %v", ErrUpstreamUnreachable, err)
	case errors.Is(err, llm.ErrUpstreamError):
		return fmt.Errorf("%w: %v", ErrUpstreamError, err)
	default:
		return err
	}
}

func buildRequest(req CompletionRequest, stream bool, maxTokens int) ([]byte, error) {
	uReq, err := buildUpstreamRequest(req, stream, maxTokens)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(uReq)
	if err != nil {
		return nil, fmt.Errorf("chat: encode upstream request: %w", err)
	}
	return body, nil
}

func buildUpstreamRequest(req CompletionRequest, stream bool, maxTokens int) (upstreamRequest, error) {
	if strings.TrimSpace(req.Model) == "" {
		return upstreamRequest{}, fmt.Errorf("%w: model is empty", ErrInvalidMessage)
	}
	messages := make([]upstreamMessage, 0, len(req.Messages))
	for _, message := range req.Messages {
		if message.Role == "tool" {
			messages = append(messages, upstreamMessage{
				Role:       "tool",
				Content:    message.Text,
				ToolCallID: message.ToolCallID,
			})
			continue
		}
		if len(message.ToolCalls) > 0 {
			calls := make([]upstreamToolCall, 0, len(message.ToolCalls))
			for _, tc := range message.ToolCalls {
				calls = append(calls, upstreamToolCall{
					ID:   tc.ID,
					Type: "function",
					Function: upstreamToolFunction{
						Name:      tc.Name,
						Arguments: tc.Arguments,
					},
				})
			}
			msg := upstreamMessage{
				Role:      message.Role,
				ToolCalls: calls,
			}
			if strings.TrimSpace(message.Text) != "" {
				msg.Content = strings.TrimSpace(message.Text)
			}
			messages = append(messages, msg)
			continue
		}
		content := any(strings.TrimSpace(message.Text))
		if len(message.Images) > 0 {
			parts := make([]upstreamContentPart, 0, len(message.Images)+1)
			if strings.TrimSpace(message.Text) != "" {
				parts = append(parts, upstreamContentPart{Type: "text", Text: message.Text})
			}
			for _, image := range message.Images {
				parts = append(parts, upstreamContentPart{
					Type: "image_url",
					ImageURL: &upstreamImageURL{
						URL: "data:" + image.MediaType + ";base64," + image.Data,
					},
				})
			}
			content = parts
		}
		messages = append(messages, upstreamMessage{Role: message.Role, Content: content})
	}
	uReq := upstreamRequest{
		Model:     req.Model,
		Messages:  messages,
		Stream:    stream,
		MaxTokens: maxTokens,
	}
	if len(req.Tools) > 0 {
		uReq.Tools = req.Tools
		uReq.ToolChoice = "auto"
	}
	return uReq, nil
}
