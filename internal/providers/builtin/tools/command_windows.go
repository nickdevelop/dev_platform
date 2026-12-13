//go:build windows

package tools

import (
	"context"
	"os/exec"
	"strings"

	"devplatform/internal/core/platform"
)

func resolveShell() (string, []string, string) {
	shells := platform.New().PTY().ScanShells()
	for _, sh := range shells {
		if sh.ID == "git-bash" && strings.TrimSpace(sh.Path) != "" {
			return sh.Path, []string{"-c"}, "Git Bash"
		}
	}
	return "cmd.exe", []string{"/c"}, "cmd.exe"
}

func buildShellCommand(ctx context.Context, cmdStr string) *exec.Cmd {
	exe, prefix, _ := resolveShell()
	args := append(prefix, cmdStr)
	return exec.CommandContext(ctx, exe, args...)
}

// ActiveShellName returns the human-readable shell used by the bash tool on this host.
func ActiveShellName() string {
	_, _, name := resolveShell()
	return name
}
