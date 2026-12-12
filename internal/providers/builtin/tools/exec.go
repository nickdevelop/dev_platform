package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"devplatform/internal/core/platform"
)

const maxCommandCaptureBytes = 10 * 1024 * 1024 // 10MB safety cap against OOM

type execCommandArgs struct {
	Command   string `json:"command"`
	TimeoutMS int    `json:"timeout_ms,omitempty"`
}

var forbiddenCommands = []string{
	"rm -rf /",
	"rm -rf /*",
	"mkfs",
	":(){ :|:& };:",
	"dd if=/dev/zero",
	"dd if=/dev/null",
	"shutdown",
	"reboot",
	"init 0",
	"init 6",
}

func handleExecuteCommand(ctx context.Context, workDir string, argsJSON string) (string, error) {
	var args execCommandArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("invalid execute_command arguments: %w", err)
	}
	cmdStr := strings.TrimSpace(args.Command)
	if cmdStr == "" {
		return "", errors.New("execute_command: command is required")
	}

	// Security check for catastrophic commands
	lowerCmd := strings.ToLower(cmdStr)
	for _, f := range forbiddenCommands {
		if strings.Contains(lowerCmd, f) {
			return "", fmt.Errorf("security policy: command contains forbidden pattern %q", f)
		}
	}

	execCtx := ctx
	var cancel context.CancelFunc
	if args.TimeoutMS > 0 {
		execCtx, cancel = context.WithTimeout(ctx, time.Duration(args.TimeoutMS)*time.Millisecond)
		defer cancel()
	}

	cmd := buildShellCommand(execCtx, cmdStr)
	cmd.Dir = workDir
	// Ensure child commands never block waiting for interactive stdin from the host.
	cmd.Stdin = nil

	// Configure process group via core platform abstraction
	osPlatform := platform.New()
	_ = osPlatform.Process().Configure(cmd)
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return osPlatform.Process().Terminate(cmd.Process.Pid)
	}
	cmd.WaitDelay = 2 * time.Second

	stdoutBuf := limitedBuffer{limit: maxCommandCaptureBytes}
	stderrBuf := limitedBuffer{limit: maxCommandCaptureBytes}

	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	if startErr := cmd.Start(); startErr != nil {
		return "", fmt.Errorf("start command: %w", startErr)
	}

	// Attach child to platform supervision so it's reaped if platform dies
	_ = osPlatform.Process().Attach(cmd.Process)

	waitErr := cmd.Wait()

	exitCode := 0
	timedOut := false
	if waitErr != nil {
		var exitErr *exec.ExitError
		if ctx.Err() != nil {
			return "", ctx.Err()
		} else if args.TimeoutMS > 0 && errors.Is(execCtx.Err(), context.DeadlineExceeded) {
			timedOut = true
		} else if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			return "", fmt.Errorf("command execution failed: %w", waitErr)
		}
	}

	var raw strings.Builder
	if timedOut {
		raw.WriteString(fmt.Sprintf("Command timed out after %d ms:\n", args.TimeoutMS))
	} else {
		raw.WriteString(fmt.Sprintf("Exit Code: %d\n", exitCode))
	}
	if stdoutBuf.Len() > 0 {
		raw.WriteString("Stdout:\n")
		raw.WriteString(stdoutBuf.String())
		if stdoutBuf.truncated {
			raw.WriteString("\n[... stdout capture capped at 10MB ...]\n")
		}
	}
	if stderrBuf.Len() > 0 {
		if stdoutBuf.Len() > 0 {
			raw.WriteString("\n")
		}
		raw.WriteString("Stderr:\n")
		raw.WriteString(stderrBuf.String())
		if stderrBuf.truncated {
			raw.WriteString("\n[... stderr capture capped at 10MB ...]\n")
		}
	}
	if !timedOut && stdoutBuf.Len() == 0 && stderrBuf.Len() == 0 {
		raw.WriteString("(No output)")
	}

	full := raw.String()
	trunc := TruncateTail(full, DefaultMaxOutputLines, DefaultMaxOutputBytes)
	if !trunc.Truncated {
		return full, nil
	}

	var out strings.Builder
	if timedOut {
		out.WriteString(fmt.Sprintf("Command timed out after %d ms (showing tail):\n", args.TimeoutMS))
	} else {
		out.WriteString(fmt.Sprintf("Exit Code: %d (output truncated, showing tail):\n", exitCode))
	}
	out.WriteString(trunc.Content)
	out.WriteString(fmt.Sprintf("\n\n[... showing last %d of %d lines (%s of %s)",
		trunc.OutputLines, trunc.TotalLines, FormatSize(trunc.OutputBytes), FormatSize(trunc.TotalBytes)))
	if sc := SessionContextFrom(ctx); sc != nil {
		if path, err := sc.WriteTempOutput("cmd", full); err == nil {
			out.WriteString(fmt.Sprintf(". Full output saved to %s; use read_file with offset/limit to inspect earlier lines", path))
		}
	}
	out.WriteString(" ...]\n")
	return out.String(), nil
}

type limitedBuffer struct {
	bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (n int, err error) {
	if b.truncated {
		return len(p), nil
	}
	remaining := b.limit - b.Buffer.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		b.truncated = true
		n, err = b.Buffer.Write(p[:remaining])
		if err != nil {
			return n, err
		}
		return len(p), nil
	}
	return b.Buffer.Write(p)
}
