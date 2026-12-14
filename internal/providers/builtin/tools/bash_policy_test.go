package tools

import "testing"

func TestBashPolicyClassification(t *testing.T) {
	safe := []string{
		"git status",
		"git diff --stat",
		"git log -n 5 --oneline",
		"git branch --show-current",
		"pwd",
		"go version",
		"ls -la internal/app",
	}
	for _, cmd := range safe {
		if !IsSafeReadOnlyBashCommand(cmd) {
			t.Errorf("expected %q to be classified safe read-only", cmd)
		}
	}

	unsafe := []string{
		"git status && rm -rf /tmp/x",
		"git diff > patch.txt",
		"git branch -D feature",
		"git checkout .",
		"go test ./...",
		"rm -rf ./dist",
		"echo $(whoami)",
		"cat foo | grep bar",
		"find . -delete",
	}
	for _, cmd := range unsafe {
		if IsSafeReadOnlyBashCommand(cmd) {
			t.Errorf("expected %q NOT to be classified safe read-only", cmd)
		}
	}

	highRisk := []string{
		"rm -rf ./tmp",
		"git reset --hard HEAD~1",
		"git push --force origin main",
	}
	for _, cmd := range highRisk {
		if !IsHighRiskBashCommand(cmd) {
			t.Errorf("expected %q to be flagged high risk", cmd)
		}
	}
	if IsHighRiskBashCommand("go test ./...") {
		t.Errorf("go test should not be flagged high risk")
	}
}
