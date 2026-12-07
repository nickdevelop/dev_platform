package mcp

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type bridgeTestProvider struct{}

func (bridgeTestProvider) ListTools(context.Context) ([]Tool, error) {
	return []Tool{{
		Name:        "echo",
		Description: "Echo input text",
		InputSchema: json.RawMessage(`{"type":"object"}`),
	}}, nil
}

func (bridgeTestProvider) CallTool(_ context.Context, name string, args json.RawMessage, _ ExecutionMeta) (CallToolResult, error) {
	var in struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(args, &in)
	return CallToolResult{
		Content: []ContentItem{{Type: "text", Text: name + ":" + in.Text}},
	}, nil
}

func TestServeHTTPStdioBridge(t *testing.T) {
	const token = "bridge-secret-token"
	srv := NewServer(ServerOptions{
		Name:     "bridge-test",
		Version:  "1.0.0",
		Provider: bridgeTestProvider{},
	})
	var seenSessionHeader string
	handler := srv.HTTPHandler(HTTPOptions{
		Source: "bridge_test",
		Authorize: func(r *http.Request) bool {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
				return false
			}
			if sid := r.Header.Get("Mcp-Session-Id"); sid != "" {
				seenSessionHeader = sid
			}
			return true
		},
	})
	ts := httptest.NewServer(handler)
	defer ts.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hi"}}}`,
	}, "\n") + "\n"

	var stdout bytes.Buffer
	err := ServeHTTPStdioBridge(context.Background(), HTTPBridgeOptions{
		URL:         ts.URL,
		BearerToken: token,
	}, strings.NewReader(input), &stdout)
	if err != nil {
		t.Fatalf("ServeHTTPStdioBridge: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC response lines (notification produces none), got %d:\n%s", len(lines), stdout.String())
	}
	if seenSessionHeader == "" {
		t.Fatal("expected Mcp-Session-Id to be propagated on subsequent requests")
	}

	var callResp RPCResponse
	if err := json.Unmarshal([]byte(lines[2]), &callResp); err != nil {
		t.Fatalf("unmarshal tools/call response: %v", err)
	}
	if callResp.Error != nil {
		t.Fatalf("unexpected RPC error: %+v", callResp.Error)
	}
	raw, _ := json.Marshal(callResp.Result)
	if !strings.Contains(string(raw), "hi") {
		t.Fatalf("expected echo result to contain 'hi', got %s", raw)
	}
}

func TestServeHTTPStdioBridgeUnauthorizedReturnsRPCError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer ts.Close()

	var stdout bytes.Buffer
	err := ServeHTTPStdioBridge(context.Background(), HTTPBridgeOptions{
		URL:         ts.URL,
		BearerToken: "wrong",
	}, strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"tools/list"}`+"\n"), &stdout)
	if err != nil {
		t.Fatalf("ServeHTTPStdioBridge: %v", err)
	}
	var resp RPCResponse
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Error == nil || !strings.Contains(resp.Error.Message, "401") {
		t.Fatalf("expected 401 RPC error, got %+v", resp.Error)
	}
}
