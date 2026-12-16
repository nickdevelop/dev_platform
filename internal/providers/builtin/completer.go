package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"devplatform/internal/core/llm"
)

// completer is the embedded agent's OpenAI-compatible streaming client. It
// delegates HTTP transport, SSE parsing, secret redaction, and tool-call
// aggregation to the shared core/llm package.
type completer struct {
	client *http.Client
}

// chatMessage is one OpenAI chat message. Content is a JSON string, or the
// encoded parts array of a multimodal user message, or null on tool-call
// assistant messages.
type chatMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	ToolCalls  []wireToolCall  `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
}

func textMessage(role, text string) chatMessage {
	encoded, _ := json.Marshal(text)
	return chatMessage{Role: role, Content: encoded}
}

// contentPart is one element of a multimodal content array.
type contentPart struct {
	Type     string       `json:"type"`
	Text     string       `json:"text,omitempty"`
	ImageURL *imageURLRef `json:"image_url,omitempty"`
}

// imageURLRef carries a base64 data URL for one image.
type imageURLRef struct {
	URL string `json:"url"`
}

// wireToolCall is a complete tool invocation on an assistant message.
type wireToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function wireFunctionCall `json:"function"`
}

// wireFunctionCall names the tool and carries its JSON argument text.
type wireFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// MarshalJSON renders the call on the OpenAI wire format, where arguments is a
// JSON-encoded string, never an object: strict services (DeepSeek among them)
// reject the object form with "expected string, received object".
func (f wireFunctionCall) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	}{Name: f.Name, Arguments: normalizeToolArguments(f.Arguments)})
}

// normalizeToolArguments keeps the replayed argument text decodable: an empty
// or malformed fragment becomes "{}" so a later request still parses.
func normalizeToolArguments(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		return "{}"
	}
	return trimmed
}

// wireToolCallDelta is one streamed fragment of a tool call: arguments arrive
// split across many deltas and are joined by index.
type wireToolCallDelta struct {
	Index    int    `json:"index"`
	ID       string `json:"id,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}

// streamDelta is one parsed delta of an SSE choice.
type streamDelta struct {
	Text         string
	Reasoning    string
	ToolCalls    []wireToolCallDelta
	FinishReason string
}

// assistantResult is the finished reply of one completion call.
type assistantResult struct {
	Text      string
	Reasoning string
	ToolCalls []wireToolCall
	Finish    string
	Usage     *llm.StreamUsage
}

// toolSchema is one tool schema in the OpenAI wire format.
type toolSchema struct {
	Type     string           `json:"type"`
	Function toolFunctionSpec `json:"function"`
}

type toolFunctionSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type wireStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// chatRequest is the wire request; note the model is required.
type chatRequest struct {
	Model         string             `json:"model"`
	Messages      []chatMessage      `json:"messages"`
	Stream        bool               `json:"stream"`
	StreamOptions *wireStreamOptions `json:"stream_options,omitempty"`
	Tools         []toolSchema       `json:"tools,omitempty"`
	MaxTokens     int                `json:"max_tokens,omitempty"`
}

// streamChat performs one streaming completion. Deltas are passed to onDelta
// as they arrive; the return value is the fully aggregated assistant message.
func (c *completer) streamChat(ctx context.Context, endpoint ModelEndpoint, history []contextMessage, tools []toolSchema, onDelta func(streamDelta)) (*assistantResult, error) {
	wireMessages := toWireMessages(history, endpoint)
	res, err := c.streamChatOnce(ctx, endpoint, wireMessages, tools, true, onDelta)
	if err != nil && isStreamOptionsRejected(err) {
		return c.streamChatOnce(ctx, endpoint, wireMessages, tools, false, onDelta)
	}
	return res, err
}

func isStreamOptionsRejected(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "400") && strings.Contains(msg, "stream_options")
}

func (c *completer) streamChatOnce(ctx context.Context, endpoint ModelEndpoint, wireMessages []chatMessage, tools []toolSchema, includeUsage bool, onDelta func(streamDelta)) (*assistantResult, error) {
	req := chatRequest{
		Model:    endpoint.ModelID,
		Messages: wireMessages,
		Stream:   true,
		Tools:    tools,
	}
	if includeUsage {
		req.StreamOptions = &wireStreamOptions{IncludeUsage: true}
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("builtin: encode completion request: %w", err)
	}

	var textBuf, reasoningBuf strings.Builder
	var acc llm.ToolCallAccumulator
	result := &assistantResult{}

	err = llm.StreamChatCompletions(
		ctx,
		c.client,
		endpoint.BaseURL,
		endpoint.APIKey,
		body,
		llm.StreamOptions{SkipMalformedChunks: true},
		func(chunk llm.StreamChunk) error {
			if chunk.Usage != nil {
				result.Usage = chunk.Usage
			}
			delta := streamDelta{
				Text:         chunk.Text,
				Reasoning:    chunk.Reasoning,
				FinishReason: chunk.FinishReason,
			}
			for _, tc := range chunk.ToolCalls {
				var d wireToolCallDelta
				d.Index = tc.Index
				d.ID = tc.ID
				d.Function.Name = tc.Name
				d.Function.Arguments = tc.Arguments
				delta.ToolCalls = append(delta.ToolCalls, d)
			}
			acc.Add(chunk.ToolCalls)
			if chunk.Text != "" {
				textBuf.WriteString(chunk.Text)
			}
			if chunk.Reasoning != "" {
				reasoningBuf.WriteString(chunk.Reasoning)
			}
			if chunk.FinishReason != "" {
				result.Finish = chunk.FinishReason
			}
			if onDelta != nil && (delta.Text != "" || delta.Reasoning != "" || len(delta.ToolCalls) > 0) {
				onDelta(delta)
			}
			return nil
		},
	)
	if err != nil {
		return nil, fmt.Errorf("builtin: model stream failed: %w", err)
	}

	result.Text = textBuf.String()
	result.Reasoning = reasoningBuf.String()
	for _, tc := range acc.Drain() {
		callType := tc.Type
		if callType == "" {
			callType = "function"
		}
		result.ToolCalls = append(result.ToolCalls, wireToolCall{
			ID:   tc.ID,
			Type: callType,
			Function: wireFunctionCall{
				Name:      tc.Name,
				Arguments: tc.Arguments,
			},
		})
	}
	return result, nil
}
