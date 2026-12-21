package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm/logger"

	"devplatform/internal/app/database"
	"devplatform/internal/app/projects"
	"devplatform/internal/core/agents"
	coremcp "devplatform/internal/core/mcp"
)

func newTestEnv(t *testing.T) (*Service, *projects.Service, string) {
	t.Helper()

	dataDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		dataDir = t.TempDir()
	}
	db, err := database.Open(dataDir)
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	if err := database.Migrate(db); err != nil {
		t.Fatalf("database.Migrate: %v", err)
	}
	db.Logger = logger.Discard
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	projSvc := projects.NewService(db)
	svc := NewService(
		NewRepository(db),
		dataDir,
		WithProjectEnsurer(projSvc),
		WithOrganizerBackend(agents.BackendID("test-organizer")),
	)
	if err := svc.Bootstrap(); err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	return svc, projSvc, dataDir
}

func TestBootstrapIdempotencyAndAgentsMD(t *testing.T) {
	svc, projSvc, dataDir := newTestEnv(t)

	ws := svc.Workspace()
	if ws.OrganizerProjectID == 0 {
		t.Fatal("expected non-zero organizerProjectId")
	}
	if ws.OrganizerBackend != "test-organizer" {
		t.Fatalf("organizerBackend = %q, want test-organizer", ws.OrganizerBackend)
	}
	// Hidden system project must not appear in regular project listing.
	listed, err := projSvc.List()
	if err != nil {
		t.Fatalf("projects.List: %v", err)
	}
	if len(listed) != 0 {
		t.Fatalf("expected regular project list empty, got %+v", listed)
	}

	// Second Bootstrap must be idempotent.
	if err := svc.Bootstrap(); err != nil {
		t.Fatalf("second Bootstrap: %v", err)
	}
	if svc.Workspace().OrganizerProjectID != ws.OrganizerProjectID {
		t.Fatal("organizerProjectID changed on second Bootstrap")
	}

	bases, err := svc.ListBases()
	if err != nil {
		t.Fatalf("ListBases: %v", err)
	}
	if len(bases) != 1 || !bases[0].IsInbox || bases[0].Slug != InboxSlug {
		t.Fatalf("expected single inbox base, got %+v", bases)
	}

	agentsData, err := os.ReadFile(filepath.Join(dataDir, "knowledge", AgentsMDFilename))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	agentsText := string(agentsData)
	if !strings.Contains(agentsText, "`inbox`") || !strings.Contains(agentsText, "记忆抑制") {
		t.Fatalf("AGENTS.md missing expected sections:\n%s", agentsText)
	}
}

func TestBaseCRUDTreeDocsAndSecurity(t *testing.T) {
	svc, _, dataDir := newTestEnv(t)

	var events []DocumentChangedEvent
	svc.OnDocumentChanged(func(ev DocumentChangedEvent) {
		events = append(events, ev)
	})

	// Inbox cannot be updated or deleted.
	if _, err := svc.UpdateBase(InboxSlug, UpdateBaseInput{Name: "x"}); !errors.Is(err, ErrInboxProtected) {
		t.Fatalf("UpdateBase(inbox) err = %v, want ErrInboxProtected", err)
	}
	if err := svc.DeleteBase(InboxSlug); !errors.Is(err, ErrInboxProtected) {
		t.Fatalf("DeleteBase(inbox) err = %v, want ErrInboxProtected", err)
	}

	// Create custom KB.
	arch, err := svc.CreateBase(CreateBaseInput{
		Slug:        "arch-specs",
		Name:        "架构规范",
		Description: "系统架构与边界约束",
	})
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	if arch.Slug != "arch-specs" {
		t.Fatalf("slug = %q", arch.Slug)
	}

	// AGENTS.md updated with new KB.
	agentsData, err := os.ReadFile(filepath.Join(dataDir, "knowledge", AgentsMDFilename))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	if !strings.Contains(string(agentsData), "`arch-specs`") {
		t.Fatalf("AGENTS.md missing arch-specs")
	}

	// Create dir & doc.
	if _, err := svc.CreateDir("arch-specs", "backend"); err != nil {
		t.Fatalf("CreateDir: %v", err)
	}
	docContent := "---\ntitle: 五层边界\ntags: [架构, Go]\n---\n\n# 五层边界\n\n正文内容。\n"
	saved, err := svc.SaveDoc("arch-specs", SaveDocInput{
		Path:       "backend/boundaries.md",
		Content:    docContent,
		CreateOnly: true,
	})
	if err != nil {
		t.Fatalf("SaveDoc: %v", err)
	}
	if saved.Frontmatter.Title != "五层边界" || len(saved.Frontmatter.Tags) != 2 {
		t.Fatalf("unexpected frontmatter: %+v", saved.Frontmatter)
	}

	// CreateOnly conflict.
	if _, err := svc.SaveDoc("arch-specs", SaveDocInput{
		Path:       "backend/boundaries.md",
		Content:    "dup",
		CreateOnly: true,
	}); !errors.Is(err, ErrNodeExists) {
		t.Fatalf("CreateOnly duplicate err = %v, want ErrNodeExists", err)
	}

	// Reject non-.md files and traversal.
	if _, err := svc.SaveDoc("arch-specs", SaveDocInput{Path: "bad.txt", Content: "x"}); !errors.Is(err, ErrInvalidExt) {
		t.Fatalf("non-md err = %v, want ErrInvalidExt", err)
	}
	if _, err := svc.ReadDoc("arch-specs", "../inbox/secret.md"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("traversal err = %v, want ErrInvalidPath", err)
	}

	// Hidden dotfiles and AGENTS.md must not appear in tree.
	_ = os.WriteFile(filepath.Join(dataDir, "knowledge", "arch-specs", ".hidden.md"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(dataDir, "knowledge", "arch-specs", "note.txt"), []byte("x"), 0o644)
	tree, err := svc.Tree("arch-specs")
	if err != nil {
		t.Fatalf("Tree: %v", err)
	}
	if tree.DocCount != 1 || len(tree.Nodes) != 1 || tree.Nodes[0].Name != "backend" {
		t.Fatalf("unexpected tree: %+v", tree)
	}

	// Rename doc.
	ren, err := svc.RenameNode(RenameNodeInput{
		KBSlug:  "arch-specs",
		OldPath: "backend/boundaries.md",
		NewName: "layers.md",
	})
	if err != nil {
		t.Fatalf("RenameNode: %v", err)
	}
	if ren.NewPath != "backend/layers.md" {
		t.Fatalf("RenameNode NewPath = %q", ren.NewPath)
	}

	// Move doc to inbox.
	mv, err := svc.MoveNode(MoveNodeInput{
		SourceKBSlug: "arch-specs",
		SourcePath:   "backend/layers.md",
		TargetKBSlug: InboxSlug,
		TargetDir:    "",
	})
	if err != nil {
		t.Fatalf("MoveNode: %v", err)
	}
	if mv.TargetPath != "layers.md" {
		t.Fatalf("MoveNode TargetPath = %q", mv.TargetPath)
	}

	// Delete doc in inbox, delete custom KB.
	if err := svc.DeleteNode(InboxSlug, "layers.md"); err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}
	if err := svc.DeleteBase("arch-specs"); err != nil {
		t.Fatalf("DeleteBase: %v", err)
	}
	if len(events) < 4 {
		t.Fatalf("expected OnDocumentChanged events, got %d", len(events))
	}
}

func TestMCPProviderSaveToInbox(t *testing.T) {
	svc, _, _ := newTestEnv(t)
	fixedNow := time.Date(2026, 12, 15, 16, 10, 0, 0, time.Local)
	svc.now = func() time.Time { return fixedNow }

	provider := NewMCPProvider(svc)
	tools, err := provider.ListTools(context.Background())
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools) != 3 || tools[0].Name != ToolSaveToInbox || tools[1].Name != ToolReadDoc || tools[2].Name != ToolSuggestEdit {
		t.Fatalf("unexpected tools: %+v", tools)
	}

	args := json.RawMessage(`{"title":"SSE 断连排查","content":"# 结论\n\n一切正常。","tags":["SSE","排查"]}`)
	res1, err := provider.CallTool(context.Background(), ToolSaveToInbox, args, coremcp.ExecutionMeta{SessionID: "sess-128"})
	if err != nil || res1.IsError {
		t.Fatalf("CallTool 1 failed: (%+v, %v)", res1, err)
	}
	var out1 SaveToInboxResult
	if err := json.Unmarshal([]byte(res1.ExtractText()), &out1); err != nil {
		t.Fatalf("decode result 1: %v", err)
	}
	if out1.Filename != "2026-12-15-sse-断连排查.md" {
		t.Fatalf("filename 1 = %q", out1.Filename)
	}

	// Second call with same title should deduplicate with -2.
	res2, err := provider.CallTool(context.Background(), ToolSaveToInbox, args, coremcp.ExecutionMeta{SessionID: "sess-129"})
	if err != nil || res2.IsError {
		t.Fatalf("CallTool 2 failed: (%+v, %v)", res2, err)
	}
	var out2 SaveToInboxResult
	if err := json.Unmarshal([]byte(res2.ExtractText()), &out2); err != nil {
		t.Fatalf("decode result 2: %v", err)
	}
	if out2.Filename != "2026-12-15-sse-断连排查-2.md" {
		t.Fatalf("filename 2 = %q", out2.Filename)
	}

	doc, err := svc.ReadDoc(InboxSlug, out1.Filename)
	if err != nil {
		t.Fatalf("ReadDoc: %v", err)
	}
	if doc.Frontmatter.SourceSession != "sess-128" || doc.Frontmatter.Title != "SSE 断连排查" {
		t.Fatalf("unexpected frontmatter: %+v", doc.Frontmatter)
	}
}

func TestMCPProviderReadDoc(t *testing.T) {
	svc, _, _ := newTestEnv(t)
	if _, err := svc.SaveDoc(InboxSlug, SaveDocInput{
		Path:    "guides/workflow.md",
		Content: "---\ntitle: 发布流程\n---\n\n1. 跑单测\n2. 发布\n",
	}); err != nil {
		t.Fatalf("SaveDoc: %v", err)
	}

	provider := NewMCPProvider(svc)
	res, err := provider.CallTool(context.Background(), ToolReadDoc, json.RawMessage(`{"kb":"inbox","path":"guides/workflow.md"}`), coremcp.ExecutionMeta{})
	if err != nil || res.IsError {
		t.Fatalf("CallTool knowledge_read failed: (%+v, %v)", res, err)
	}
	var doc DocumentDetail
	if err := json.Unmarshal([]byte(res.ExtractText()), &doc); err != nil {
		t.Fatalf("decode doc: %v", err)
	}
	if doc.KBSlug != InboxSlug || doc.Path != "guides/workflow.md" || doc.Frontmatter.Title != "发布流程" {
		t.Fatalf("unexpected doc metadata: %+v", doc)
	}
	if !strings.Contains(doc.Content, "1. 跑单测") {
		t.Fatalf("unexpected content: %q", doc.Content)
	}

	missingRes, err := provider.CallTool(context.Background(), ToolReadDoc, json.RawMessage(`{"kb":"inbox","path":"missing.md"}`), coremcp.ExecutionMeta{})
	if err != nil || !missingRes.IsError {
		t.Fatalf("expected error result for missing doc, got (%+v, %v)", missingRes, err)
	}
}

func TestMCPProviderSuggestEditLifecycle(t *testing.T) {
	svc, _, _ := newTestEnv(t)
	fixedNow := time.Date(2026, 12, 21, 10, 30, 0, 0, time.Local)
	svc.now = func() time.Time { return fixedNow }

	if _, err := svc.CreateBase(CreateBaseInput{Slug: "specs", Name: "规范库"}); err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	if _, err := svc.SaveDoc("specs", SaveDocInput{
		Path:    "architecture/api.md",
		Content: "# API 规范\n\n默认超时 5s。\n",
	}); err != nil {
		t.Fatalf("SaveDoc: %v", err)
	}

	provider := NewMCPProvider(svc)
	args := json.RawMessage(`{"kb":"specs","path":"architecture/api.md","title":"修正超时默认值","suggestion":"默认超时已调整为 30s。","tags":["API","修订"]}`)
	res, err := provider.CallTool(context.Background(), ToolSuggestEdit, args, coremcp.ExecutionMeta{SessionID: "sess-200"})
	if err != nil || res.IsError {
		t.Fatalf("CallTool suggest failed: (%+v, %v)", res, err)
	}
	var out SuggestEditResult
	if err := json.Unmarshal([]byte(res.ExtractText()), &out); err != nil {
		t.Fatalf("decode suggest result: %v", err)
	}
	if out.KBSlug != InboxSlug || out.TargetKB != "specs" || out.TargetPath != "architecture/api.md" {
		t.Fatalf("unexpected suggest result: %+v", out)
	}
	if out.TargetURL != "/knowledge/specs?doc=architecture%2Fapi.md" {
		t.Fatalf("unexpected target_url: %q", out.TargetURL)
	}

	list, err := svc.ListSuggestions("specs", "architecture/api.md")
	if err != nil {
		t.Fatalf("ListSuggestions: %v", err)
	}
	if len(list) != 1 || list[0].InboxPath != out.Filename || list[0].SourceSession != "sess-200" {
		t.Fatalf("unexpected suggestions: %+v", list)
	}
	if !strings.Contains(list[0].Content, "默认超时已调整为 30s") {
		t.Fatalf("unexpected suggestion content: %q", list[0].Content)
	}

	// Rejecting deletes the inbox file and clears the comment list.
	if err := svc.DeleteSuggestion(out.Filename); err != nil {
		t.Fatalf("DeleteSuggestion: %v", err)
	}
	listAfter, err := svc.ListSuggestions("specs", "architecture/api.md")
	if err != nil {
		t.Fatalf("ListSuggestions after delete: %v", err)
	}
	if len(listAfter) != 0 {
		t.Fatalf("expected 0 suggestions after delete, got %+v", listAfter)
	}

	// Regular inbox note cannot be deleted via DeleteSuggestion.
	saved, err := svc.SaveToInbox(SaveToInboxInput{Title: "普通笔记", Content: "正文"})
	if err != nil {
		t.Fatalf("SaveToInbox: %v", err)
	}
	if err := svc.DeleteSuggestion(saved.Filename); err == nil {
		t.Fatalf("expected error deleting non-suggestion inbox file")
	}
}
