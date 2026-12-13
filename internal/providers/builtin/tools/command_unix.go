//go:build !windows

package tools

import (
	"context"
	"os/exec"
)

func resolveShell() (string, []string, string) {
	if bashPath, err := exec.LookPath("bash"); err == nil && bashPath != "" {
		return bashPath, []string{"-c"}, "bash"
	}
	return "sh", []string{"-c"}, "sh"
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
