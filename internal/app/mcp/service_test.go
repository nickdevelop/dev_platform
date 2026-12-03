package mcp

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"devplatform/internal/app/database"
	"devplatform/internal/app/secrets"
	coremcp "devplatform/internal/core/mcp"
)

type fakeBuiltin struct{}

func (f *fakeBuiltin) ListTools(ctx context.Context) ([]coremcp.Tool, error) {
	return []coremcp.Tool{
		{
			Name:        "memory_search",
			Description: "Search built-in memory",
			InputSchema: json.RawMessage(`{"type":"object"}`),
		},
	}, nil
}

func (f *fakeBuiltin) CallTool(ctx context.Context, name string, args json.RawMessage, meta coremcp.ExecutionMeta) (coremcp.CallToolResult, error) {
	return coremcp.TextResult("builtin:"+name+":"+meta.Source, false), nil
}

type fakeRemoteProvider struct{}

func (f *fakeRemoteProvider) ListTools(ctx context.Context) ([]coremcp.Tool, error) {
	return []coremcp.Tool{
		{
			Name:        "query",
			Description: "Run SQL query",
			InputSchema: json.RawMessage(`{"type":"object"}`),
		},
	}, nil
}

func (f *fakeRemoteProvider) CallTool(ctx context.Context, name string, args json.RawMessage, meta coremcp.ExecutionMeta) (coremcp.CallToolResult, error) {
	return coremcp.TextResult("remote_ok:"+string(args), false), nil
}

func TestUnifiedMCPAggregationFilteringAndGatewayAuth(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	db, err := database.Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		sqlDB, _ := db.DB()
		if sqlDB != nil {
			_ = sqlDB.Close()
		}
	})
	if err := database.Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	store, err := secrets.NewStore(dataDir)
	if err != nil {
		t.Fatalf("secrets.NewStore: %v", err)
	}

	// Start a mock external Streamable HTTP MCP server.
	remoteSrv := coremcp.NewServer(coremcp.ServerOptions{
		Name:     "pg",
		Provider: &fakeRemoteProvider{},
	})
	remoteHTTP := httptest.NewServer(remoteSrv.HTTPHandler(coremcp.HTTPOptions{}))
	defer remoteHTTP.Close()

	svc := NewService(db, store, WithListenAddrResolver(func() string { return ":18080" }))
	defer svc.Close()

	svc.RegisterBuiltin(BuiltinRegistration{
		Slug:        "memory",
		Name:        "记忆系统",
		Description: "内置长期记忆",
		Provider:    &fakeBuiltin{},
	})

	created, err := svc.CreateServer(context.Background(), ServerInput{
		Slug:      "postgres",
		Name:      "Postgres MCP",
		Transport: coremcp.TransportHTTP,
		URL:       remoteHTTP.URL,
		Headers:   map[string]string{"X-Api-Key": "super-secret-xyz"},
	})
	if err != nil {
		t.Fatalf("CreateServer: %v", err)
	}
	if created.Status != StatusConnected || created.ToolCount != 1 {
		t.Fatalf("unexpected external server DTO: %+v", created)
	}

	// 1. Full list (for coding agent) includes both builtin memory + postgres__query.
	allTools := svc.ListExecutableTools(context.Background(), nil, true)
	if len(allTools) != 2 {
		t.Fatalf("expected 2 aggregated tools, got %+v", allTools)
	}

	// 2. Filtered list (for AI assistant selecting only "memory").
	memOnly := svc.ListExecutableTools(context.Background(), []string{"memory"}, false)
	if len(memOnly) != 1 || memOnly[0].Name != "memory_search" {
		t.Fatalf("expected only memory_search when filtered, got %+v", memOnly)
	}

	// 3. Execute external tool through aggregator.
	out, isExt, err := svc.ExecuteTool(context.Background(), "postgres__query", `{"sql":"SELECT 1"}`, coremcp.ExecutionMeta{Source: "agent"})
	if err != nil || !isExt || !strings.Contains(out, "remote_ok") {
		t.Fatalf("ExecuteTool external failed: out=%q isExt=%v err=%v", out, isExt, err)
	}

	// 4. Unified Gateway HTTP endpoint requires Bearer token.
	gw := httptest.NewServer(svc.GatewayHandler())
	defer gw.Close()

	if _, err := coremcp.Connect(context.Background(), coremcp.ServerSpec{
		Name:      "noauth",
		Transport: coremcp.TransportHTTP,
		URL:       gw.URL,
	}); err == nil {
		t.Fatal("expected unauthenticated gateway connection to be rejected")
	}

	token, err := svc.EnsureGatewayToken(context.Background())
	if err != nil || token == "" {
		t.Fatalf("EnsureGatewayToken: %v", err)
	}
	client, err := coremcp.Connect(context.Background(), coremcp.ServerSpec{
		Name:      "auth",
		Transport: coremcp.TransportHTTP,
		URL:       gw.URL,
		Headers:   map[string]string{"Authorization": "Bearer " + token},
	})
	if err != nil {
		t.Fatalf("Connect unified gateway: %v", err)
	}
	defer client.Close()

	gwTools, err := client.ListTools(context.Background())
	if err != nil || len(gwTools) != 2 {
		t.Fatalf("gateway tools = %+v err=%v", gwTools, err)
	}
	res, err := client.CallTool(context.Background(), "memory_search", json.RawMessage(`{}`))
	if err != nil || res.IsError || !strings.Contains(res.ExtractText(), "builtin:memory_search:external_mcp") {
		t.Fatalf("gateway CallTool failed: res=%+v err=%v", res, err)
	}
}
