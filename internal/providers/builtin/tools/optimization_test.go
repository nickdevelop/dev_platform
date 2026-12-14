package tools

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRegistryToolSetExact8Tools(t *testing.T) {
	reg := NewRegistryWithOptions(RegistryOptions{DisableAutoDownload: true})
	defs := reg.Definitions()

	want := map[string]bool{
		ToolRead:    true,
		ToolWrite:   true,
		ToolEdit:    true,
		ToolLS:      true,
		ToolFind:    true,
		ToolGrep:    true,
		ToolBash:    true,
		ToolAskUser: true,
	}
	if len(defs) != len(want) {
		t.Fatalf("registered %d tools, want %d", len(defs), len(want))
	}
	for _, d := range defs {
		if !want[d.Function.Name] {
			t.Fatalf("unexpected tool registered: %q", d.Function.Name)
		}
		if strings.TrimSpace(d.Function.Description) == "" {
			t.Fatalf("tool %q has empty description", d.Function.Name)
		}
		if !json.Valid(d.Function.Parameters) {
			t.Fatalf("tool %q parameters is invalid JSON: %s", d.Function.Name, string(d.Function.Parameters))
		}
		delete(want, d.Function.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing expected tools: %v", want)
	}
}

func TestLSTruncation(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 15; i++ {
		name := fmt.Sprintf("file_%02d.txt", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	reg := NewRegistryWithOptions(RegistryOptions{DisableAutoDownload: true})
	out, err := reg.Execute(context.Background(), dir, ToolLS, `{"limit": 5}`)
	if err != nil {
		t.Fatalf("ls failed: %v", err)
	}
	if !strings.Contains(out, "5 entries limit reached (15 total entries)") {
		t.Fatalf("expected limit truncation notice, got:\n%s", out)
	}
}

func TestFindAndGrepGitignoreGoFallback(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("dist/\n*.log\n!keep.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(dir, "dist"), 0o755)
	_ = os.MkdirAll(filepath.Join(dir, "src"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "dist/bundle.js"), []byte("NEEDLE_TOKEN\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "app.log"), []byte("NEEDLE_TOKEN\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "keep.log"), []byte("NEEDLE_TOKEN\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "src/main.go"), []byte("package main\n// NEEDLE_TOKEN\n"), 0o644)

	matches, _, err := runGoFindSearch(context.Background(), dir, dir, "**/*", 100)
	if err != nil {
		t.Fatalf("runGoFindSearch failed: %v", err)
	}
	joined := strings.Join(matches, "\n")
	if strings.Contains(joined, "dist/bundle.js") || strings.Contains(joined, "app.log") {
		t.Fatalf("expected gitignored files to be skipped, got:\n%s", joined)
	}
	if !strings.Contains(joined, "src/main.go") || !strings.Contains(joined, "keep.log") {
		t.Fatalf("expected non-ignored and negated files to be found, got:\n%s", joined)
	}

	grepLines, count, _, err := runGoGrepSearch(context.Background(), dir, dir, true, "NEEDLE_TOKEN", "", false, true, 0, 100)
	if err != nil {
		t.Fatalf("runGoGrepSearch failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected 2 matches (src/main.go and keep.log), got %d: %v", count, grepLines)
	}
	grepJoined := strings.Join(grepLines, "\n")
	if strings.Contains(grepJoined, "dist/bundle.js") || strings.Contains(grepJoined, "app.log") {
		t.Fatalf("grep leaked gitignored files:\n%s", grepJoined)
	}
}

func TestGrepOptionsGoFallback(t *testing.T) {
	dir := t.TempDir()
	content := "line1\nTarget.Call(a+b)\nline3\nline4\n"
	if err := os.WriteFile(filepath.Join(dir, "code.ts"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.md"), []byte("Target.Call(a+b)\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	lines, count, _, err := runGoGrepSearch(
		context.Background(), dir, dir, true,
		"target.call(a+b)", "*.ts", true, true, 1, 50,
	)
	if err != nil {
		t.Fatalf("runGoGrepSearch failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 match, got %d (%v)", count, lines)
	}
	out := strings.Join(lines, "\n")
	if !strings.Contains(out, "code.ts-1- line1") ||
		!strings.Contains(out, "code.ts:2: Target.Call(a+b)") ||
		!strings.Contains(out, "code.ts-3- line3") {
		t.Fatalf("unexpected context grep output:\n%s", out)
	}
	if strings.Contains(out, "ignore.md") {
		t.Fatalf("glob filter failed, included ignore.md:\n%s", out)
	}
}

func TestToolBinManagerResolveAndBackgroundInstall(t *testing.T) {
	goos, goarch := hostOSArch()
	if goos == "windows" || (goarch != "amd64" && goarch != "arm64") {
		t.Skip("tar.gz archive test runs on unix amd64/arm64 hosts")
	}

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	fakeBin := []byte("#!/bin/sh\necho rg 14.0.0\n")
	if err := tw.WriteHeader(&tar.Header{
		Name: "ripgrep-14.0.0/rg",
		Mode: 0o755,
		Size: int64(len(fakeBin)),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(fakeBin); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	archiveBytes := buf.Bytes()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/BurntSushi/ripgrep/releases/latest":
			w.Header().Set("Location", "https://github.com/BurntSushi/ripgrep/releases/tag/14.0.0")
			w.WriteHeader(http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/BurntSushi/ripgrep/releases/download/14.0.0/"):
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(archiveBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	// Isolate PATH so system rg isn't picked up first.
	t.Setenv("PATH", t.TempDir())

	dataDir := t.TempDir()
	mgr := newToolBinManager(dataDir, false)
	mgr.releaseBaseURL = server.URL

	// First Resolve must return "" immediately without blocking, and trigger background install.
	if got := mgr.Resolve("rg"); got != "" {
		t.Fatalf("expected empty immediate resolve before install, got %q", got)
	}

	expectedPath := filepath.Join(dataDir, "bin", "rg")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(expectedPath); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(expectedPath); err != nil {
		t.Fatalf("expected background install to create %q: %v", expectedPath, err)
	}
	if got := mgr.Resolve("rg"); got != expectedPath {
		t.Fatalf("expected Resolve to return %q after install, got %q", expectedPath, got)
	}

	// Verify DisableAutoDownload prevents background install.
	dataDir2 := t.TempDir()
	mgrDisabled := newToolBinManager(dataDir2, true)
	mgrDisabled.releaseBaseURL = server.URL
	if got := mgrDisabled.Resolve("rg"); got != "" {
		t.Fatalf("expected empty resolve when disabled, got %q", got)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dataDir2, "bin", "rg")); !os.IsNotExist(err) {
		t.Fatalf("expected no binary downloaded when DisableAutoDownload=true")
	}
}

func TestAskUserToolValidationAndContext(t *testing.T) {
	reg := NewRegistryWithOptions(RegistryOptions{DisableAutoDownload: true})

	// 1. Missing question
	_, err := reg.Execute(context.Background(), t.TempDir(), ToolAskUser, `{"questions":[]}`)
	if err == nil || !strings.Contains(err.Error(), "required") {
		t.Fatalf("expected validation error for empty questions, got: %v", err)
	}

	// 2. Missing UserAsker in context
	_, err = reg.Execute(context.Background(), t.TempDir(), ToolAskUser, `{"questions":[{"question":"Which DB?"}]}`)
	if err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("expected unavailable error without UserAsker, got: %v", err)
	}

	// 3. Flat single-question fallback + UserAsker invoked
	var captured AskUserArgs
	ctx := WithUserAsker(context.Background(), func(_ context.Context, args AskUserArgs) (string, error) {
		captured = args
		b, _ := json.Marshal(args)
		return string(b), nil
	})
	out, err := reg.Execute(ctx, t.TempDir(), ToolAskUser, `{"question":"Pick one","options":[{"label":"A"}]}`)
	if err != nil {
		t.Fatalf("ask_user failed: %v", err)
	}
	if len(captured.Questions) != 1 || captured.Questions[0].Question != "Pick one" {
		t.Fatalf("captured = %+v", captured)
	}
	if !strings.Contains(out, "Pick one") {
		t.Fatalf("unexpected output: %s", out)
	}
}
