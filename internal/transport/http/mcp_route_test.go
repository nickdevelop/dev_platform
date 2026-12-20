package http

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewHTTPHandlerRoutesMCPGatewayWithBearerAuth(t *testing.T) {
	deps := newFullDependencies(t)
	// Give MCP service a token via EnsureGatewayToken (in-memory fallback when secrets nil).
	token, err := deps.MCP.EnsureGatewayToken(context.Background())
	if err != nil {
		t.Fatalf("EnsureGatewayToken: %v", err)
	}

	handler := NewHTTPHandler(deps)
	ts := httptest.NewServer(handler)
	defer ts.Close()

	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","clientInfo":{"name":"test","version":"1.0"}}}`)

	// Missing Bearer token -> 401
	resp, err := http.Post(ts.URL+"/mcp", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST /mcp: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /mcp status = %d, want 401", resp.StatusCode)
	}

	// Valid Bearer token -> 200 (no browser cookie or CSRF required)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /mcp with token: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("authenticated /mcp status = %d, want 200", resp2.StatusCode)
	}
}

func TestWrapMCPGatewayRecoversPanicAndPreservesFlush(t *testing.T) {
	panicHandler := wrapMCPGateway(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	panicHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("panic status = %d, want 500", rec.Code)
	}
	if got := rec.Body.String(); got != `{"error":"internal_error"}` {
		t.Fatalf("panic body = %q, want internal_error JSON", got)
	}

	flushed := false
	sseHandler := wrapMCPGateway(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Fatal("wrapped writer does not implement http.Flusher")
		}
		w.WriteHeader(http.StatusOK)
		flusher.Flush()
		flushed = true
	}))
	recSSE := httptest.NewRecorder()
	sseHandler.ServeHTTP(recSSE, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if !flushed || !recSSE.Flushed {
		t.Fatal("expected wrapped writer to forward Flush()")
	}
}
