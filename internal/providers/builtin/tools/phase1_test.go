package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTruncateHeadAndTail(t *testing.T) {
	// Head truncation by byte limit
	var lines []string
	for i := 0; i < 100; i++ {
		lines = append(lines, strings.Repeat("a", 100))
	}
	content := strings.Join(lines, "\n")
	head := TruncateHead(content, 2000, 1024)
	if !head.Truncated || head.TruncatedBy != "bytes" {
		t.Fatalf("expected head byte truncation, got %+v", head)
	}
	if head.OutputBytes > 1024 {
		t.Fatalf("head output bytes %d exceeded 1024", head.OutputBytes)
	}

	// Tail truncation preserves the final lines (e.g. error stack trace)
	var cmdLines []string
	for i := 1; i <= 3000; i++ {
		cmdLines = append(cmdLines, "log line")
	}
	cmdLines[len(cmdLines)-1] = "FATAL_ERROR_AT_END"
	tail := TruncateTail(strings.Join(cmdLines, "\n"), 100, 50*1024)
	if !tail.Truncated || tail.TruncatedBy != "lines" {
		t.Fatalf("expected tail line truncation, got %+v", tail)
	}
	if !strings.Contains(tail.Content, "FATAL_ERROR_AT_END") {
		t.Fatalf("tail truncation dropped the final error line")
	}
}

func TestExecuteCommandSpillsTempOutputAndAutoCleans(t *testing.T) {
	dir := t.TempDir()
	sc := NewSessionContext()
	ctx := WithSessionContext(context.Background(), sc)

	reg := NewRegistry()
	// Generate > 60KB of output with a distinct tail marker
	args, _ := json.Marshal(map[string]any{
		"command": "python3 -c 'print(\"x\" * 70 + \"\\n\" )*900; print(\"TAIL_MARKER\")' 2>/dev/null || awk 'BEGIN{for(i=0;i<1000;i++) printf \"%070d\\n\", i; print \"TAIL_MARKER\"}'",
	})
	out, err := reg.Execute(ctx, dir, ToolExecuteCommand, string(args))
	if err != nil {
		t.Fatalf("execute_command failed: %v", err)
	}
	if !strings.Contains(out, "TAIL_MARKER") {
		t.Fatalf("expected TAIL_MARKER in truncated tail output, got:\n%s", out)
	}
	if !strings.Contains(out, "Full output saved to ") {
		t.Fatalf("expected spilled temp file hint in output, got:\n%s", out)
	}

	// Verify temp directory exists before Close and is removed after Close
	sc.mu.Lock()
	tempDir := sc.tempDir
	sc.mu.Unlock()
	if tempDir == "" {
		t.Fatalf("expected tempDir to be created")
	}
	if _, statErr := os.Stat(tempDir); statErr != nil {
		t.Fatalf("expected tempDir %q to exist: %v", tempDir, statErr)
	}

	sc.Close()
	if _, statErr := os.Stat(tempDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected tempDir %q to be removed after Close, got err=%v", tempDir, statErr)
	}
}

func TestReadBeforeEditAndExternalChangeDetection(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(filePath, []byte("hello world\nline two\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	sc := NewSessionContext()
	defer sc.Close()
	ctx := WithSessionContext(context.Background(), sc)
	reg := NewRegistry()

	editArgs, _ := json.Marshal(map[string]any{
		"path":       "sample.txt",
		"old_string": "hello world",
		"new_string": "hello agent",
	})

	// 1. Editing before reading must fail
	if _, err := reg.Execute(ctx, dir, ToolEditFile, string(editArgs)); err == nil || !strings.Contains(err.Error(), "not been read yet") {
		t.Fatalf("expected read-before-edit error, got: %v", err)
	}

	// 2. Read the file
	readArgs, _ := json.Marshal(map[string]any{"path": "sample.txt"})
	if _, err := reg.Execute(ctx, dir, ToolReadFile, string(readArgs)); err != nil {
		t.Fatalf("read_file failed: %v", err)
	}

	// 3. Simulate external modification
	if err := os.WriteFile(filePath, []byte("hello world\nmodified externally\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Execute(ctx, dir, ToolEditFile, string(editArgs)); err == nil || !strings.Contains(err.Error(), "modified externally") {
		t.Fatalf("expected external modification error, got: %v", err)
	}

	// 4. Re-read and edit succeeds
	if _, err := reg.Execute(ctx, dir, ToolReadFile, string(readArgs)); err != nil {
		t.Fatalf("re-read failed: %v", err)
	}
	if _, err := reg.Execute(ctx, dir, ToolEditFile, string(editArgs)); err != nil {
		t.Fatalf("edit after re-read failed: %v", err)
	}
}

func TestEditFuzzyMatchUniqueAndAmbiguous(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "fuzzy.go")
	// File has trailing spaces and CRLF
	orig := "func alpha() {\r\n\tmsg := \"hi\"   \r\n\treturn\r\n}\r\n"
	if err := os.WriteFile(filePath, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	sc := NewSessionContext()
	defer sc.Close()
	ctx := WithSessionContext(context.Background(), sc)
	reg := NewRegistry()

	readArgs, _ := json.Marshal(map[string]any{"path": "fuzzy.go"})
	if _, err := reg.Execute(ctx, dir, ToolReadFile, string(readArgs)); err != nil {
		t.Fatal(err)
	}

	// Smart quotes and no trailing spaces in old_string should uniquely fuzzy-match
	editArgs, _ := json.Marshal(map[string]any{
		"path":       "fuzzy.go",
		"old_string": "\tmsg := \u201chi\u201d\n\treturn",
		"new_string": "\tmsg := \"hello\"\n\treturn",
	})
	if _, err := reg.Execute(ctx, dir, ToolEditFile, string(editArgs)); err != nil {
		t.Fatalf("expected fuzzy match to succeed, got: %v", err)
	}

	updated, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updated), "\tmsg := \"hello\"\r\n") {
		t.Fatalf("expected CRLF preservation and updated text, got: %q", string(updated))
	}
}

func TestReadFileByteLimit(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "huge_line.txt")
	if err := os.WriteFile(filePath, []byte(strings.Repeat("x", DefaultMaxOutputBytes+1024)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := NewRegistry()
	readArgs, _ := json.Marshal(map[string]any{"path": "huge_line.txt"})
	out, err := reg.Execute(context.Background(), dir, ToolReadFile, string(readArgs))
	if err != nil {
		t.Fatalf("read_file failed: %v", err)
	}
	if !strings.Contains(out, "exceeds 50.0KB byte limit") {
		t.Fatalf("expected byte limit message, got: %s", out)
	}
}
