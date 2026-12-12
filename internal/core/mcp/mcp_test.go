package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type stubProvider struct {
	tools []Tool
	call  func(ctx context.Context, name string, args json.RawMessage, meta ExecutionMeta) (CallToolResult, error)
}

func (p *stubProvider) ListTools(ctx context.Context) ([]Tool, error) {
	return p.tools, nil
}

func (p *stubProvider) CallTool(ctx context.Context, name string, args json.RawMessage, meta ExecutionMeta) (CallToolResult, error) {
	return p.call(ctx, name, args, meta)
}

func TestInitializeParamsMarshal(t *testing.T) {
	raw, err := json.Marshal(InitializeParams{
		ProtocolVersion: ProtocolVersion,
		Capabilities:    map[string]any{},
		ClientInfo:      Implementation{Name: "dev_platform", Version: "test"},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// 回归：omitempty 会吃掉空 capabilities map，严格校验的 MCP 服务端会拒绝请求。
	if !strings.Contains(string(raw), `"capabilities":{}`) {
		t.Fatalf("marshaled initialize params must keep empty capabilities, got %s", raw)
	}
}

func TestServerAndHTTPClientRoundTrip(t *testing.T) {
	provider := &stubProvider{
		tools: []Tool{
			{
				Name:        "memory_search",
				Description: "Search memory",
				InputSchema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}}}`),
			},
		},
		call: func(ctx context.Context, name string, args json.RawMessage, meta ExecutionMeta) (CallToolResult, error) {
			return TextResult("called:"+name+":"+string(args), false), nil
		},
	}

	srv := NewServer(ServerOptions{
		Name:     "dev_platform",
		Version:  "1.0.0",
		Provider: provider,
	})
	handler := srv.HTTPHandler(HTTPOptions{
		Authorize: func(r *http.Request) bool {
			return r.Header.Get("Authorization") == "Bearer secret-token"
		},
	})
	ts := httptest.NewServer(handler)
	defer ts.Close()

	// Unauthorized client should fail.
	_, err := Connect(context.Background(), ServerSpec{
		Name:      "unauth",
		Transport: TransportHTTP,
		URL:       ts.URL,
	})
	if err == nil {
		t.Fatal("expected unauthorized connect to fail")
	}

	// Authorized client roundtrip.
	client, err := Connect(context.Background(), ServerSpec{
		Name:      "auth",
		Transport: TransportHTTP,
		URL:       ts.URL,
		Headers:   map[string]string{"Authorization": "Bearer secret-token"},
	})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer client.Close()

	if err := client.Ping(context.Background()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	tools, err := client.ListTools(context.Background())
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "memory_search" {
		t.Fatalf("unexpected tools: %+v", tools)
	}

	res, err := client.CallTool(context.Background(), "memory_search", json.RawMessage(`{"query":"hello"}`))
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if got := res.ExtractText(); got != `called:memory_search:{"query":"hello"}` {
		t.Fatalf("CallTool text = %q", got)
	}
}

func TestServerStdioRoundTrip(t *testing.T) {
	provider := &stubProvider{
		tools: []Tool{{
			Name:        "ping_tool",
			InputSchema: json.RawMessage(`{"type":"object"}`),
		}},
		call: func(ctx context.Context, name string, args json.RawMessage, meta ExecutionMeta) (CallToolResult, error) {
			return TextResult("pong:"+meta.Source, false), nil
		},
	}
	srv := NewServer(ServerOptions{Provider: provider})

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","clientInfo":{"name":"test","version":"1.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"ping_tool","arguments":{}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out, ExecutionMeta{Source: "stdio_test"}); err != nil && err != io.EOF {
		t.Fatalf("ServeStdio: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC responses, got %d: %s", len(lines), out.String())
	}
	if !strings.Contains(lines[2], "pong:stdio_test") {
		t.Fatalf("unexpected tool response: %s", lines[2])
	}
}

func TestHTTPHandler_GETSSEOutlivesServerWriteTimeout(t *testing.T) {
	srv := NewServer(ServerOptions{Provider: &stubProvider{}})
	handler := srv.HTTPHandler(HTTPOptions{
		KeepAliveInterval: 25 * time.Millisecond,
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	httpSrv := &http.Server{
		Handler:      handler,
		WriteTimeout: 75 * time.Millisecond,
	}
	go func() { _ = httpSrv.Serve(ln) }()
	defer func() { _ = httpSrv.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 220*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String(), nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if count := strings.Count(string(body), ": keep-alive"); count < 4 {
		t.Fatalf("expected >=4 keep-alive frames past 75ms WriteTimeout, got %d (%q)", count, string(body))
	}
}
