package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"devplatform/internal/app/database"
	"devplatform/internal/app/secrets"
	"devplatform/internal/core/agents"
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

func TestTestServerReusesStoredSecrets(t *testing.T) {
	dataDir := t.TempDir()
	db, err := database.Open(filepath.Join(dataDir, "mcp-test-secrets.db"))
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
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

	remoteSrv := coremcp.NewServer(coremcp.ServerOptions{
		Name:     "auth-remote",
		Provider: &fakeRemoteProvider{},
	})
	remoteHandler := remoteSrv.HTTPHandler(coremcp.HTTPOptions{})
	authHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-token-123" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		remoteHandler.ServeHTTP(w, r)
	}))
	defer authHTTP.Close()

	svc := NewService(db, store)
	defer svc.Close()

	created, err := svc.CreateServer(context.Background(), ServerInput{
		Slug:      "auth-demo",
		Name:      "Auth Demo",
		Transport: coremcp.TransportHTTP,
		URL:       authHTTP.URL,
		Headers:   map[string]string{"Authorization": "Bearer secret-token-123"},
	})
	if err != nil {
		t.Fatalf("CreateServer: %v", err)
	}

	// Without ServerID and without Headers, TestServer must fail with 401.
	if _, err := svc.TestServer(context.Background(), ServerInput{
		Slug:      created.Slug,
		Name:      created.Name,
		Transport: coremcp.TransportHTTP,
		URL:       authHTTP.URL,
	}); err == nil {
		t.Fatal("expected TestServer without ServerID/Headers to fail 401")
	}

	// With ServerID and omitted Headers, TestServer reuses stored secret headers.
	tools, err := svc.TestServer(context.Background(), ServerInput{
		ServerID:  created.ID,
		Slug:      created.Slug,
		Name:      created.Name,
		Transport: coremcp.TransportHTTP,
		URL:       authHTTP.URL,
	})
	if err != nil {
		t.Fatalf("TestServer with ServerID failed: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "auth-demo__query" {
		t.Fatalf("unexpected tools from TestServer: %+v", tools)
	}
}

func TestToolConfigEnableDisableAliasAndDescription(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	db, err := database.Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := database.Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	remoteSrv := coremcp.NewServer(coremcp.ServerOptions{
		Name:     "pg",
		Provider: &fakeRemoteProvider{},
	})
	remoteHTTP := httptest.NewServer(remoteSrv.HTTPHandler(coremcp.HTTPOptions{}))
	defer remoteHTTP.Close()

	svc := NewService(db, nil)
	defer svc.Close()
	svc.RegisterBuiltin(BuiltinRegistration{
		Slug:        "memory",
		Name:        "记忆系统",
		Description: "内置长期记忆",
		Provider:    &fakeBuiltin{},
	})

	if _, err := svc.CreateServer(context.Background(), ServerInput{
		Slug:      "postgres",
		Name:      "Postgres MCP",
		Transport: coremcp.TransportHTTP,
		URL:       remoteHTTP.URL,
	}); err != nil {
		t.Fatalf("CreateServer: %v", err)
	}

	// 1. Set alias and custom description on external tool.
	alias := "run_sql"
	desc := "Execute SQL via platform alias"
	updatedSrv, err := svc.UpdateToolConfig(context.Background(), "postgres", ToolConfigInput{
		RawName:     "query",
		Alias:       &alias,
		Description: &desc,
	})
	if err != nil {
		t.Fatalf("UpdateToolConfig external: %v", err)
	}
	if len(updatedSrv.Tools) != 1 || updatedSrv.Tools[0].Name != "run_sql" || updatedSrv.Tools[0].RawName != "query" || updatedSrv.Tools[0].Description != desc {
		t.Fatalf("unexpected updated tool summary: %+v", updatedSrv.Tools)
	}

	// 2. Conflict check: builtin tool cannot reuse "run_sql".
	if _, err := svc.UpdateToolConfig(context.Background(), "memory", ToolConfigInput{
		RawName: "memory_search",
		Alias:   &alias,
	}); err == nil {
		t.Fatal("expected alias conflict error")
	}

	// 3. Internal ListExecutableTools & ExecuteTool use alias and custom description.
	execTools := svc.ListExecutableTools(context.Background(), nil, true)
	foundAlias := false
	for _, et := range execTools {
		if et.Name == "run_sql" && et.Description == desc {
			foundAlias = true
		}
		if et.Name == "postgres__query" {
			t.Fatal("default name postgres__query should not be exposed when alias is set")
		}
	}
	if !foundAlias {
		t.Fatalf("expected run_sql in ListExecutableTools, got %+v", execTools)
	}
	out, isExt, err := svc.ExecuteTool(context.Background(), "run_sql", `{"sql":"SELECT 1"}`, coremcp.ExecutionMeta{Source: "agent"})
	if err != nil || !isExt || !strings.Contains(out, "remote_ok") {
		t.Fatalf("ExecuteTool by alias failed: out=%q isExt=%v err=%v", out, isExt, err)
	}
	if _, _, err := svc.ExecuteTool(context.Background(), "postgres__query", `{}`, coremcp.ExecutionMeta{Source: "agent"}); err == nil {
		t.Fatal("expected old default name postgres__query to be rejected when aliased")
	}

	// 4. External unified gateway also exposes alias & custom description.
	gw := httptest.NewServer(svc.GatewayHandler())
	defer gw.Close()
	token, _ := svc.EnsureGatewayToken(context.Background())
	gwClient, err := coremcp.Connect(context.Background(), coremcp.ServerSpec{
		Name:      "gw",
		Transport: coremcp.TransportHTTP,
		URL:       gw.URL,
		Headers:   map[string]string{"Authorization": "Bearer " + token},
	})
	if err != nil {
		t.Fatalf("Connect gateway: %v", err)
	}
	defer gwClient.Close()
	gwTools, err := gwClient.ListTools(context.Background())
	if err != nil {
		t.Fatalf("gateway ListTools: %v", err)
	}
	gwMatched := false
	for _, gt := range gwTools {
		if gt.Name == "run_sql" && gt.Description == desc {
			gwMatched = true
		}
	}
	if !gwMatched {
		t.Fatalf("expected gateway to expose aliased tool, got %+v", gwTools)
	}
	gwRes, err := gwClient.CallTool(context.Background(), "run_sql", json.RawMessage(`{"sql":"SELECT 2"}`))
	if err != nil || gwRes.IsError || !strings.Contains(gwRes.ExtractText(), "remote_ok") {
		t.Fatalf("gateway CallTool by alias failed: res=%+v err=%v", gwRes, err)
	}

	// 5. Disable tool: hidden from ListExecutableTools & gateway, rejected on ExecuteTool, still visible in ListServers.
	disabled := false
	afterDisable, err := svc.UpdateToolConfig(context.Background(), "postgres", ToolConfigInput{
		RawName: "query",
		Enabled: &disabled,
	})
	if err != nil {
		t.Fatalf("disable tool: %v", err)
	}
	if afterDisable.ToolCount != 1 || afterDisable.EnabledToolCount != 0 || afterDisable.Tools[0].Enabled {
		t.Fatalf("unexpected counts/state after disable: %+v", afterDisable)
	}
	for _, et := range svc.ListExecutableTools(context.Background(), nil, true) {
		if et.Name == "run_sql" {
			t.Fatal("disabled tool should not appear in ListExecutableTools")
		}
	}
	if _, _, err := svc.ExecuteTool(context.Background(), "run_sql", `{}`, coremcp.ExecutionMeta{Source: "agent"}); err == nil {
		t.Fatal("expected disabled tool ExecuteTool to fail")
	}

	// 6. Re-enable and clear alias/description -> restores default name & description.
	enabled := true
	empty := ""
	restored, err := svc.UpdateToolConfig(context.Background(), "postgres", ToolConfigInput{
		RawName:     "query",
		Enabled:     &enabled,
		Alias:       &empty,
		Description: &empty,
	})
	if err != nil {
		t.Fatalf("restore tool: %v", err)
	}
	if restored.Tools[0].Name != "postgres__query" || !restored.Tools[0].Enabled {
		t.Fatalf("expected restored default tool, got %+v", restored.Tools[0])
	}
}

func TestEnsureExternalClientConcurrentSingleConnect(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	db, err := database.Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := database.Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	var initCount atomic.Int32
	remoteSrv := coremcp.NewServer(coremcp.ServerOptions{
		Name:     "pg",
		Provider: &fakeRemoteProvider{},
	})
	baseHandler := remoteSrv.HTTPHandler(coremcp.HTTPOptions{})
	slowInitHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"method":"initialize"`) {
			initCount.Add(1)
			time.Sleep(30 * time.Millisecond)
		}
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		baseHandler.ServeHTTP(w, r)
	}))
	defer slowInitHTTP.Close()

	svc := NewService(db, nil)
	defer svc.Close()

	if _, err := svc.CreateServer(context.Background(), ServerInput{
		Slug:      "pg",
		Name:      "PG",
		Transport: coremcp.TransportHTTP,
		URL:       slowInitHTTP.URL,
	}); err != nil {
		t.Fatalf("CreateServer: %v", err)
	}

	// Disconnect client so ensureExternalClient must reconnect concurrently.
	svc.mu.Lock()
	for id, mc := range svc.clients {
		if mc != nil && mc.client != nil {
			_ = mc.client.Close()
		}
		delete(svc.clients, id)
	}
	svc.mu.Unlock()

	row, found, err := svc.repo.GetServerBySlug("pg")
	if err != nil || !found {
		t.Fatalf("GetServerBySlug: found=%v err=%v", found, err)
	}

	initCount.Store(0)
	const workers = 6
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			if _, _, _, err := svc.ensureExternalClient(context.Background(), row); err != nil {
				t.Errorf("ensureExternalClient: %v", err)
			}
		}()
	}
	wg.Wait()

	if got := initCount.Load(); got != 1 {
		t.Fatalf("expected concurrent ensureExternalClient calls to initialize once, got %d", got)
	}
}

type fakeAutoInjectAdapter struct {
	agents.AgentAdapter
}

func (fakeAutoInjectAdapter) MCPAutoInjected() bool { return true }

func TestListAgentSyncStatusesIncludesAutoInjected(t *testing.T) {
	db, err := database.Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		sqlDB, _ := db.DB()
		_ = sqlDB.Close()
	})
	if err := database.Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	catalog, err := agents.NewCatalog(
		agents.BackendDescriptor{ID: agents.BackendAgy, Label: "Antigravity", Binary: "agy", SupportsMCP: true},
	)
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	registry := agents.NewRegistry()
	if err := registry.Register(agents.BackendAgy, fakeAutoInjectAdapter{}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	svc := NewService(db, nil,
		WithCatalogAndRegistry(catalog, registry),
		WithListenAddrResolver(func() string { return "127.0.0.1:18080" }),
	)
	defer svc.Close()

	statuses := svc.ListAgentSyncStatuses(context.Background())
	if len(statuses) != 1 {
		t.Fatalf("expected 1 status item, got %d", len(statuses))
	}
	st := statuses[0].Status
	if !st.Supported || !st.Synced || !st.AutoMounted || st.ConfigPath != "acp (session auto-injected)" {
		t.Fatalf("unexpected auto-injected status: %+v", st)
	}

	cfg, enabled, err := svc.GatewayConfig(context.Background())
	if err != nil || !enabled {
		t.Fatalf("GatewayConfig = (%+v, %v, %v), want enabled", cfg, enabled, err)
	}
	if cfg.URL != "http://127.0.0.1:18080/mcp" || cfg.BearerToken == "" {
		t.Fatalf("unexpected GatewayConfig: %+v", cfg)
	}
}

func TestEnsureExternalToolsRetriesAfterCooldown(t *testing.T) {
	db, err := database.Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		sqlDB, _ := db.DB()
		_ = sqlDB.Close()
	})
	if err := database.Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	var healthy atomic.Bool
	remoteSrv := coremcp.NewServer(coremcp.ServerOptions{
		Name:     "pg",
		Provider: &fakeRemoteProvider{},
	})
	baseHandler := remoteSrv.HTTPHandler(coremcp.HTTPOptions{})
	flakyHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		baseHandler.ServeHTTP(w, r)
	}))
	defer flakyHTTP.Close()

	svc := NewService(db, nil)
	svc.retryCooldown = 25 * time.Millisecond
	defer svc.Close()

	if _, err := svc.CreateServer(context.Background(), ServerInput{
		Slug:      "flaky",
		Name:      "Flaky",
		Transport: coremcp.TransportHTTP,
		URL:       flakyHTTP.URL,
	}); err != nil {
		t.Fatalf("CreateServer: %v", err)
	}

	// First call while upstream returns 503 puts client into StatusError.
	toolsBefore := svc.ListExecutableTools(context.Background(), nil, true)
	if len(toolsBefore) != 0 {
		t.Fatalf("expected 0 tools while server is down, got %+v", toolsBefore)
	}

	// Upstream recovers, within cooldown -> still cached as empty; after cooldown -> reconnects automatically.
	healthy.Store(true)
	if got := svc.ListExecutableTools(context.Background(), nil, true); len(got) != 0 {
		t.Fatalf("expected cooldown to suppress immediate reconnect, got %+v", got)
	}
	time.Sleep(40 * time.Millisecond)

	toolsAfter := svc.ListExecutableTools(context.Background(), nil, true)
	if len(toolsAfter) != 1 || toolsAfter[0].Name != "flaky__query" {
		t.Fatalf("expected automatic reconnect after cooldown, got %+v", toolsAfter)
	}
}
