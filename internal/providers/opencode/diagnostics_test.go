package opencode

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"devplatform/internal/core/agents"
)

func TestAdapterDiagnostics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture requires unix")
	}

	dir := t.TempDir()
	exe := filepath.Join(dir, "opencode")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho 'opencode v2.4.3'\n"), 0o755); err != nil {
		t.Fatalf("write fake opencode: %v", err)
	}

	adapter := New(Options{Executable: exe})
	report := adapter.Diagnostics(context.Background())
	if report.Status != agents.DiagnosticOK {
		t.Fatalf("Diagnostics status = %s, want ok; checks=%+v", report.Status, report.Checks)
	}
	if report.Version != "2.4.3" {
		t.Fatalf("Diagnostics version = %q, want 2.4.3", report.Version)
	}

	missing := New(Options{Executable: filepath.Join(dir, "missing-opencode")})
	missingReport := missing.Diagnostics(context.Background())
	if missingReport.Status != agents.DiagnosticError {
		t.Fatalf("missing Diagnostics status = %s, want error", missingReport.Status)
	}
}
