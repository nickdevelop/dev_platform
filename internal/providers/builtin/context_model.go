package builtin

import (
	"encoding/json"

	"devplatform/internal/core/agents"
)

// contextToolCall represents one tool invocation in the adapter's internal
// provider-neutral conversation context.
type contextToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// contextMessage represents one turn/tool entry in the adapter's internal
// conversation context, decoupled from any specific LLM wire format.
type contextMessage struct {
	Role       string
	Text       string
	Images     []agents.ImageAttachment
	ToolCalls  []contextToolCall
	ToolCallID string
	// ToolName and ToolArgs are populated on Role == "tool" messages so context
	// optimizers (such as micro-compaction) can inspect tool identity/target
	// without re-scanning earlier assistant messages.
	ToolName string
	ToolArgs string
}

func textContextMessage(role, text string) contextMessage {
	return contextMessage{Role: role, Text: text}
}

// toWireMessages translates provider-neutral context messages into OpenAI wire
// messages for the completer transport.
func toWireMessages(messages []contextMessage, endpoint ModelEndpoint) []chatMessage {
	out := make([]chatMessage, 0, len(messages))
	for _, msg := range messages {
		if msg.Role == "user" && len(msg.Images) > 0 && endpoint.SupportsImage {
			parts := make([]contentPart, 0, len(msg.Images)+1)
			if msg.Text != "" {
				parts = append(parts, contentPart{Type: "text", Text: msg.Text})
			}
			for _, image := range msg.Images {
				if image.Data == "" {
					continue
				}
				url := image.Data
				if len(url) < 5 || url[:5] != "data:" {
					url = "data:" + image.MediaType + ";base64," + image.Data
				}
				parts = append(parts, contentPart{Type: "image_url", ImageURL: &imageURLRef{URL: url}})
			}
			if len(parts) > 0 {
				encoded, _ := json.Marshal(parts)
				out = append(out, chatMessage{Role: "user", Content: encoded})
				continue
			}
		}

		wire := chatMessage{
			Role:       msg.Role,
			ToolCallID: msg.ToolCallID,
		}
		if len(msg.ToolCalls) > 0 {
			if msg.Text != "" {
				wire.Content = jsonOrString(msg.Text)
			}
			wire.ToolCalls = make([]wireToolCall, 0, len(msg.ToolCalls))
			for _, tc := range msg.ToolCalls {
				wire.ToolCalls = append(wire.ToolCalls, wireToolCall{
					ID:   tc.ID,
					Type: "function",
					Function: wireFunctionCall{
						Name:      tc.Name,
						Arguments: tc.Arguments,
					},
				})
			}
		} else {
			wire.Content = jsonOrString(msg.Text)
		}
		out = append(out, wire)
	}
	return out
}

func wireCallsToContext(calls []wireToolCall) []contextToolCall {
	if len(calls) == 0 {
		return nil
	}
	out := make([]contextToolCall, 0, len(calls))
	for _, c := range calls {
		out = append(out, contextToolCall{
			ID:        c.ID,
			Name:      c.Function.Name,
			Arguments: c.Function.Arguments,
		})
	}
	return out
}

func estimateContextTokens(messages []contextMessage) int {
	totalChars := 0
	for _, m := range messages {
		totalChars += len(m.Text) + 24
		for _, img := range m.Images {
			if img.Data != "" {
				totalChars += 1024
			}
		}
		for _, tc := range m.ToolCalls {
			totalChars += len(tc.Name) + len(tc.Arguments) + 24
		}
	}
	return totalChars/3 + 1
}
