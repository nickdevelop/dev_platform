package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStreamChatCompletions_SSEToolCallsAndFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, ": keep-alive\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"plan\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":1,\"id\":\"c2\",\"type\":\"function\",\"function\":{\"name\":\"b\",\"arguments\":\"{}\"}}]}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c1\",\"type\":\"function\",\"function\":{\"name\":\"a\",\"arguments\":\"{\\\"x\\\":\"}}]}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"1}\"}}]}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	var text, reasoning strings.Builder
	var acc ToolCallAccumulator
	err := StreamChatCompletions(
		context.Background(),
		NewStreamingHTTPClient(),
		server.URL+"/v1",
		"sk-test",
		[]byte(`{"model":"m","stream":true}`),
		StreamOptions{},
		func(chunk StreamChunk) error {
			text.WriteString(chunk.Text)
			reasoning.WriteString(chunk.Reasoning)
			acc.Add(chunk.ToolCalls)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("StreamChatCompletions: %v", err)
	}
	if text.String() != "ok" || reasoning.String() != "plan" {
		t.Fatalf("unexpected text=%q reasoning=%q", text.String(), reasoning.String())
	}
	calls := acc.Drain()
	if len(calls) != 2 || calls[0].Name != "a" || calls[0].Arguments != `{"x":1}` || calls[1].Name != "b" {
		t.Fatalf("unexpected calls: %+v", calls)
	}
}

func TestStreamChatCompletions_RedactsSecretOnHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "bad key sk-topsecret123")
	}))
	defer server.Close()

	err := StreamChatCompletions(
		context.Background(),
		NewStreamingHTTPClient(),
		server.URL,
		"sk-topsecret123",
		[]byte(`{"model":"m"}`),
		StreamOptions{},
		nil,
	)
	if !errors.Is(err, ErrUpstreamError) {
		t.Fatalf("err = %v, want ErrUpstreamError", err)
	}
	if strings.Contains(err.Error(), "sk-topsecret123") {
		t.Fatalf("error leaked secret: %v", err)
	}
}

func TestStreamChatCompletions_ParsesCachedTokens(t *testing.T) {
	t.Run("openai prompt_tokens_details", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
			_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":1000,\"completion_tokens\":50,\"prompt_tokens_details\":{\"cached_tokens\":800}}}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		}))
		defer server.Close()

		var got *StreamUsage
		err := StreamChatCompletions(context.Background(), NewStreamingHTTPClient(), server.URL, "k", []byte(`{}`), StreamOptions{}, func(c StreamChunk) error {
			if c.Usage != nil {
				got = c.Usage
			}
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if got == nil || got.PromptTokens != 1000 || got.CompletionTokens != 50 || got.CachedTokens != 800 {
			t.Fatalf("unexpected usage: %+v", got)
		}
	})

	t.Run("deepseek prompt_cache_hit_tokens", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":500,"completion_tokens":20,"prompt_cache_hit_tokens":320}}`)
		}))
		defer server.Close()

		var got *StreamUsage
		err := StreamChatCompletions(context.Background(), NewStreamingHTTPClient(), server.URL, "k", []byte(`{}`), StreamOptions{}, func(c StreamChunk) error {
			if c.Usage != nil {
				got = c.Usage
			}
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if got == nil || got.PromptTokens != 500 || got.CompletionTokens != 20 || got.CachedTokens != 320 {
			t.Fatalf("unexpected usage: %+v", got)
		}
	})
}
