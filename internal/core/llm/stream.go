package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultMaxSSELineBytes bounds one SSE line from an upstream LLM stream.
	DefaultMaxSSELineBytes = 4 << 20
	// DefaultMaxErrorBytes bounds upstream error detail excerpts before redaction.
	DefaultMaxErrorBytes = 500
)

// NewStreamingHTTPClient builds an HTTP client suitable for long-lived SSE
// completions: connection/handshake/header waits are bounded while overall body
// streaming is governed by the caller's context.
func NewStreamingHTTPClient() *http.Client {
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   4,
	}
	return &http.Client{Transport: transport}
}

// StreamToolCallDelta represents one streamed tool call fragment or complete call.
type StreamToolCallDelta struct {
	Index     int
	ID        string
	Type      string
	Name      string
	Arguments string
}

// StreamUsage carries token counters reported by an OpenAI-compatible stream.
type StreamUsage struct {
	PromptTokens     int
	CompletionTokens int
	CachedTokens     int
}

// StreamChunk is one normalized delta emitted while reading an OpenAI-compatible
// /chat/completions response (streaming SSE or non-stream JSON fallback).
type StreamChunk struct {
	Text         string
	Reasoning    string
	FinishReason string
	ToolCalls    []StreamToolCallDelta
	Usage        *StreamUsage
	FromFallback bool
}

// StreamOptions configures StreamChatCompletions behavior.
type StreamOptions struct {
	MaxSSELineBytes     int
	MaxErrorBytes       int
	SkipMalformedChunks bool
}

type wireToolCallFragment struct {
	Index    *int   `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}

type wireStreamChunk struct {
	Choices []struct {
		Delta struct {
			Content          json.RawMessage        `json:"content"`
			ReasoningContent string                 `json:"reasoning_content"`
			Reasoning        string                 `json:"reasoning"`
			ToolCalls        []wireToolCallFragment `json:"tool_calls"`
		} `json:"delta"`
		Message struct {
			Content          json.RawMessage        `json:"content"`
			ReasoningContent string                 `json:"reasoning_content"`
			Reasoning        string                 `json:"reasoning"`
			ToolCalls        []wireToolCallFragment `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *wireStreamUsage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// StreamChatCompletions posts payload to {baseURL}/chat/completions and invokes
// onChunk for each SSE delta or non-stream JSON fallback document.
func StreamChatCompletions(
	ctx context.Context,
	client *http.Client,
	baseURL, apiKey string,
	payload []byte,
	opts StreamOptions,
	onChunk func(StreamChunk) error,
) error {
	if client == nil {
		client = http.DefaultClient
	}
	maxLine := opts.MaxSSELineBytes
	if maxLine <= 0 {
		maxLine = DefaultMaxSSELineBytes
	}
	maxErr := opts.MaxErrorBytes
	if maxErr <= 0 {
		maxErr = DefaultMaxErrorBytes
	}

	req, err := NewPostRequest(ctx, baseURL, apiKey, "/chat/completions", payload, "text/event-stream")
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("%w: %s", ErrUpstreamUnreachable, boundedRedact(err.Error(), apiKey, maxErr))
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, int64(maxErr*4)))
		detail := strings.TrimSpace(string(body))
		if detail == "" {
			detail = http.StatusText(resp.StatusCode)
		}
		return fmt.Errorf("%w: status %d: %s", ErrUpstreamError, resp.StatusCode, boundedRedact(detail, apiKey, maxErr))
	}

	if onChunk == nil {
		onChunk = func(StreamChunk) error { return nil }
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), maxLine)
	var fallbackJSON strings.Builder
	sawSSE := false

	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") {
			continue
		}
		if strings.HasPrefix(line, "data:") {
			sawSSE = true
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "" {
				continue
			}
			if data == "[DONE]" {
				return nil
			}
			chunk, err := parseStreamChunk(data)
			if err != nil {
				if opts.SkipMalformedChunks {
					continue
				}
				return err
			}
			if err := onChunk(chunk); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(line), "{") {
			if fallbackJSON.Len() > 0 {
				fallbackJSON.WriteByte('\n')
			}
			fallbackJSON.WriteString(line)
		}
	}

	if err := scanner.Err(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("%w: %s", ErrUpstreamError, boundedRedact(err.Error(), apiKey, maxErr))
	}

	if !sawSSE && fallbackJSON.Len() > 0 {
		chunk, err := ParseCompletionDocument(fallbackJSON.String())
		if err != nil {
			return err
		}
		chunk.FromFallback = true
		return onChunk(chunk)
	}
	return nil
}

// ParseCompletionDocument parses a single non-streaming OpenAI chat completion JSON payload.
func ParseCompletionDocument(payload string) (StreamChunk, error) {
	var raw wireStreamChunk
	if err := json.Unmarshal([]byte(payload), &raw); err != nil {
		return StreamChunk{}, fmt.Errorf("%w: parse response", ErrUpstreamError)
	}
	if raw.Error != nil && raw.Error.Message != "" {
		return StreamChunk{}, fmt.Errorf("%w: %s", ErrUpstreamError, raw.Error.Message)
	}
	out := StreamChunk{}
	if len(raw.Choices) > 0 {
		choice := raw.Choices[0]
		out.FinishReason = choice.FinishReason
		out.Text = decodeContentRaw(choice.Message.Content)
		if out.Text == "" {
			out.Text = decodeContentRaw(choice.Delta.Content)
		}
		out.Reasoning = firstNonEmpty(choice.Message.ReasoningContent, choice.Message.Reasoning, choice.Delta.ReasoningContent, choice.Delta.Reasoning)
		calls := choice.Message.ToolCalls
		if len(calls) == 0 {
			calls = choice.Delta.ToolCalls
		}
		out.ToolCalls = normalizeToolCallFragments(calls)
	}
	if raw.Usage != nil {
		out.Usage = extractStreamUsage(raw.Usage)
	}
	return out, nil
}

func parseStreamChunk(payload string) (StreamChunk, error) {
	var raw wireStreamChunk
	if err := json.Unmarshal([]byte(payload), &raw); err != nil {
		return StreamChunk{}, fmt.Errorf("%w: parse stream chunk", ErrUpstreamError)
	}
	if raw.Error != nil && raw.Error.Message != "" {
		return StreamChunk{}, fmt.Errorf("%w: %s", ErrUpstreamError, raw.Error.Message)
	}
	out := StreamChunk{}
	if len(raw.Choices) > 0 {
		choice := raw.Choices[0]
		out.FinishReason = choice.FinishReason
		out.Text = decodeContentRaw(choice.Delta.Content)
		out.Reasoning = firstNonEmpty(choice.Delta.ReasoningContent, choice.Delta.Reasoning)
		out.ToolCalls = normalizeToolCallFragments(choice.Delta.ToolCalls)
	}
	if raw.Usage != nil {
		out.Usage = extractStreamUsage(raw.Usage)
	}
	return out, nil
}

type wireStreamUsage struct {
	PromptTokens         int `json:"prompt_tokens"`
	CompletionTokens     int `json:"completion_tokens"`
	PromptCacheHitTokens int `json:"prompt_cache_hit_tokens"`
	PromptTokensDetails  *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func extractStreamUsage(u *wireStreamUsage) *StreamUsage {
	if u == nil {
		return nil
	}
	cached := 0
	if u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens > 0 {
		cached = u.PromptTokensDetails.CachedTokens
	} else if u.PromptCacheHitTokens > 0 {
		cached = u.PromptCacheHitTokens
	}
	return &StreamUsage{
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		CachedTokens:     cached,
	}
}

func normalizeToolCallFragments(calls []wireToolCallFragment) []StreamToolCallDelta {
	if len(calls) == 0 {
		return nil
	}
	out := make([]StreamToolCallDelta, 0, len(calls))
	for i, c := range calls {
		idx := i
		if c.Index != nil {
			idx = *c.Index
		}
		out = append(out, StreamToolCallDelta{
			Index:     idx,
			ID:        c.ID,
			Type:      c.Type,
			Name:      c.Function.Name,
			Arguments: c.Function.Arguments,
		})
	}
	return out
}

func decodeContentRaw(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return strings.TrimSpace(string(raw))
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func boundedRedact(text, apiKey string, max int) string {
	text = strings.TrimSpace(RedactSecret(text, apiKey))
	if max > 0 && len(text) > max {
		text = text[:max]
	}
	return text
}

// ToolCallAccumulator merges streamed tool-call fragments keyed by index and
// yields complete tool calls sorted in ascending index order.
type ToolCallAccumulator struct {
	calls map[int]*StreamToolCallDelta
}

// Add merges a slice of streamed tool-call deltas.
func (a *ToolCallAccumulator) Add(deltas []StreamToolCallDelta) {
	if len(deltas) == 0 {
		return
	}
	if a.calls == nil {
		a.calls = make(map[int]*StreamToolCallDelta)
	}
	for _, d := range deltas {
		existing, ok := a.calls[d.Index]
		if !ok {
			existing = &StreamToolCallDelta{
				Index: d.Index,
				ID:    d.ID,
				Type:  d.Type,
				Name:  d.Name,
			}
			a.calls[d.Index] = existing
		} else {
			if d.ID != "" {
				existing.ID = d.ID
			}
			if d.Type != "" {
				existing.Type = d.Type
			}
			if d.Name != "" {
				if existing.Name == "" {
					existing.Name = d.Name
				} else if existing.Name != d.Name {
					existing.Name += d.Name
				}
			}
		}
		existing.Arguments += d.Arguments
	}
}

// Drain returns all accumulated tool calls in ascending index order and clears
// the accumulator.
func (a *ToolCallAccumulator) Drain() []StreamToolCallDelta {
	if len(a.calls) == 0 {
		return nil
	}
	indices := make([]int, 0, len(a.calls))
	for idx := range a.calls {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	out := make([]StreamToolCallDelta, 0, len(indices))
	for _, idx := range indices {
		out = append(out, *a.calls[idx])
	}
	a.calls = nil
	return out
}
