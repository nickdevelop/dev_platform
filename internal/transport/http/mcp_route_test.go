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
