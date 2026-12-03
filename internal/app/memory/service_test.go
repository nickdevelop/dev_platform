package memory

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"devplatform/internal/app/database"
	"devplatform/internal/app/modelconfig"
	coremcp "devplatform/internal/core/mcp"
)

type fakeProjectResolver struct {
	byPath map[string]uint
	names  map[uint]string
}

func (f *fakeProjectResolver) ResolveProjectByPath(path string) (uint, string, bool) {
	for p, id := range f.byPath {
		if strings.HasPrefix(path, p) {
			return id, f.names[id], true
		}
	}
	return 0, "", false
}

func (f *fakeProjectResolver) ProjectName(id uint) string {
	return f.names[id]
}

type fakeEmbedder struct {
	ep modelconfig.ResolvedEmbeddingModel
}

func (f *fakeEmbedder) ResolveEmbeddingModel(id uint) (modelconfig.ResolvedEmbeddingModel, error) {
	if id != f.ep.ID {
		return modelconfig.ResolvedEmbeddingModel{}, modelconfig.ErrModelNotFound
	}
	return f.ep, nil
}

type fakeLLMResolver struct {
	m modelconfig.ResolvedModel
}

func (f *fakeLLMResolver) ResolveModel(id uint) (modelconfig.ResolvedModel, error) {
	return f.m, nil
}

type fakeCompleter struct {
	reply string
}

func (f *fakeCompleter) Complete(ctx context.Context, baseURL, apiKey, modelID, systemPrompt, userPrompt string, maxTokens int) (string, error) {
	return f.reply, nil
}

func openTestDB(t *testing.T) *Service {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "data"))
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
	return NewService(db, WithProjectResolver(&fakeProjectResolver{
		byPath: map[string]uint{"/repo/alpha": 1, "/repo/beta": 2},
		names:  map[uint]string{1: "Alpha", 2: "Beta"},
	}))
}

func TestMemoryCRUDRedactionAndProjectIsolation(t *testing.T) {
	svc := openTestDB(t)
	defer svc.Close()

	// Create global preference with a secret-like token that must be redacted.
	globalMem, err := svc.Create(context.Background(), CreateInput{
		Scope:      ScopeGlobal,
		Category:   CategoryPreference,
		Title:      "包管理器偏好",
		Content:    "用户偏好使用 pnpm，密钥 sk-1234567890abcdef123456 不可泄露",
		Tags:       []string{"pnpm", "workflow"},
		Importance: 5,
	})
	if err != nil {
		t.Fatalf("Create global: %v", err)
	}
	if strings.Contains(globalMem.Content, "sk-1234567890") {
		t.Fatalf("expected secret to be redacted, got %q", globalMem.Content)
	}

	// Create project-scoped memories for project 1 and project 2.
	if _, err := svc.Create(context.Background(), CreateInput{
		Scope:         ScopeProject,
		WorkspacePath: "/repo/alpha/sub",
		Category:      CategoryDecision,
		Title:         "Alpha 鉴权规范",
		Content:       "Alpha 项目统一走 client.ts mutate 注入 X-CSRF-Token",
		Importance:    4,
		DedupKey:      "alpha:csrf",
	}); err != nil {
		t.Fatalf("Create project 1: %v", err)
	}
	if _, err := svc.Create(context.Background(), CreateInput{
		Scope:      ScopeProject,
		ProjectID:  2,
		Category:   CategoryDecision,
		Title:      "Beta 鉴权规范",
		Content:    "Beta 项目使用 OAuth2 JWT 鉴权",
		Importance: 4,
	}); err != nil {
		t.Fatalf("Create project 2: %v", err)
	}

	// Search scoped to project 1 should return global + project 1, never project 2.
	results, err := svc.Search(context.Background(), SearchQuery{
		Query:     "鉴权",
		Scope:     ScopeAll,
		ProjectID: 1,
		Limit:     10,
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 || results[0].Memory.ProjectID != 1 {
		t.Fatalf("expected only project 1 match, got %+v", results)
	}

	// DedupKey updates in-place instead of duplicating.
	updated, err := svc.Create(context.Background(), CreateInput{
		Scope:     ScopeProject,
		ProjectID: 1,
		Category:  CategoryDecision,
		Title:     "Alpha 鉴权规范 v2",
		Content:   "Alpha 统一走 client.ts",
		DedupKey:  "alpha:csrf",
	})
	if err != nil {
		t.Fatalf("Dedup update: %v", err)
	}
	items, total, err := svc.List(ListQuery{Scope: ScopeProject, ProjectID: 1})
	if err != nil || total != 1 || len(items) != 1 || items[0].ID != updated.ID {
		t.Fatalf("dedup failed: total=%d items=%+v err=%v", total, items, err)
	}

	// RecallForPrompt formats <recalled_memories> block cleanly.
	block, recalled, err := svc.RecallForPrompt(context.Background(), 0, "/repo/alpha", "pnpm workflow")
	if err != nil || len(recalled) == 0 || !strings.Contains(block, "<recalled_memories>") {
		t.Fatalf("RecallForPrompt failed: block=%q recalled=%d err=%v", block, len(recalled), err)
	}
}

func TestHybridVectorSearchAndReindex(t *testing.T) {
	embedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		vec := []float32{0.1, 0.9, 0.0}
		if strings.Contains(req.Input, "数据库") || strings.Contains(req.Input, "sqlite") {
			vec = []float32{0.95, 0.05, 0.0}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"embedding": vec}},
		})
	}))
	defer embedServer.Close()

	db, err := database.Open(filepath.Join(t.TempDir(), "data"))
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

	svc := NewService(db, WithEmbeddingResolver(&fakeEmbedder{
		ep: modelconfig.ResolvedEmbeddingModel{
			ID:      10,
			ModelID: "bge-m3",
			BaseURL: embedServer.URL,
		},
	}))
	defer svc.Close()

	if _, err := svc.UpdatePolicy(PolicyConfig{
		Enabled:          true,
		EmbeddingModelID: 10,
		AutoRecall:       true,
		RecallTopK:       5,
		RecallMinScore:   0.1,
	}); err != nil {
		t.Fatalf("UpdatePolicy: %v", err)
	}

	if _, err := svc.Create(context.Background(), CreateInput{
		Scope:      ScopeGlobal,
		Title:      "纯 Go SQLite 驱动",
		Content:    "本项目使用 glebarez/sqlite 实现零 CGO 存储",
		Importance: 5,
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Create(context.Background(), CreateInput{
		Scope:      ScopeGlobal,
		Title:      "前端图标规范",
		Content:    "禁用 Emoji，使用 Element Plus 图标",
		Importance: 3,
	}); err != nil {
		t.Fatalf("Create 2: %v", err)
	}

	// Semantic query using "数据库" has no literal keyword overlap with "纯 Go SQLite 驱动",
	// yet vector similarity must rank it #1.
	results, err := svc.Search(context.Background(), SearchQuery{
		Query: "数据库",
		Scope: ScopeGlobal,
		Limit: 5,
	})
	if err != nil || len(results) == 0 {
		t.Fatalf("Search failed: %v", err)
	}
	if results[0].Memory.Title != "纯 Go SQLite 驱动" {
		t.Fatalf("expected vector match first, got %+v", results[0])
	}

	res, err := svc.ReindexEmbeddings(context.Background())
	if err != nil || res.Updated != 2 {
		t.Fatalf("ReindexEmbeddings: %+v err=%v", res, err)
	}
}

func TestAsyncExtractAndMCPProvider(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "data"))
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

	svc := NewService(db,
		WithLLMResolver(&fakeLLMResolver{m: modelconfig.ResolvedModel{ID: 1, ModelID: "gpt-mini", BaseURL: "http://example"}}),
		WithCompleter(&fakeCompleter{
			reply: `[{"scope":"global","category":"preference","title":"使用简体中文","content":"回答一律用简体中文","tags":["lang"],"importance":4,"dedupKey":"pref:zh"}]`,
		}),
	)
	defer svc.Close()

	_, _ = svc.UpdatePolicy(PolicyConfig{
		Enabled:        true,
		AutoExtract:    true,
		ExtractModelID: 1,
		AutoRecall:     true,
		RecallTopK:     5,
		RecallMinScore: 0.1,
	})

	svc.EnqueueExtract(ExtractRequest{
		SessionID:     "sess-1",
		UserText:      "以后请用简体中文回复我",
		AssistantText: "好的，已记住您的偏好。",
	})

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		items, total, _ := svc.List(ListQuery{})
		if total > 0 && len(items) > 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	items, total, err := svc.List(ListQuery{})
	if err != nil || total != 1 || items[0].Source != SourceAutoExtract {
		t.Fatalf("async extract did not persist: total=%d items=%+v err=%v", total, items, err)
	}

	provider := NewMCPProvider(svc)
	tools, err := provider.ListTools(context.Background())
	if err != nil || len(tools) != 5 {
		t.Fatalf("expected 5 MCP tools, got %d err=%v", len(tools), err)
	}
	res, err := provider.CallTool(context.Background(), ToolMemorySearch, json.RawMessage(`{"query":"简体中文"}`), coremcp.ExecutionMeta{})
	if err != nil || res.IsError || !strings.Contains(res.ExtractText(), "使用简体中文") {
		t.Fatalf("MCP search tool failed: res=%+v err=%v", res, err)
	}
}
