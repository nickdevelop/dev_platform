package agy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"devplatform/internal/core/agents"
)

// A child that never answers initialize is killed and reaped when the start times
// out: its pid must not survive as a zombie of the platform.
func TestStartTimeoutReapsChild(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	executable := writeFakeAgy(t, `echo $$ > "`+pidFile+`"
sleep 30`)
	adapter := newPendingTestAdapter(t, executable, 250*time.Millisecond)
	ctx := context.Background()
	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	defer adapter.StopInstance(ctx, inst.ID)

	ref, err := adapter.CreateSession(ctx, inst.ID, agents.CreateSessionOptions{})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{Text: "hi"}); err == nil {
		t.Fatal("SendMessage must fail when initialize never arrives")
	}

	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("parse pid %q: %v", raw, err)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("child %d survives the failed start (kill(0) = %v), want it reaped", pid, err)
	}
}

// TestAgyChildInitUnderTerminal starts the real agy the way the platform does
// and requires a native conversation id. It needs a controlling terminal, so it
// runs only under script(1):
//
//	AGY_TTY_E2E=1 script -qfc "go test -run TestAgyChildInitUnderTerminal ./internal/providers/agy/" /dev/null
func TestAgyChildInitUnderTerminal(t *testing.T) {
	if os.Getenv("AGY_TTY_E2E") != "1" {
		t.Skip("set AGY_TTY_E2E=1 under a terminal (script -qfc) to run the real agy")
	}
	adapter := New(Options{
		Executable:   "agy",
		StartTimeout: 60 * time.Second,
	})
	ctx := context.Background()
	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	defer adapter.StopInstance(ctx, inst.ID)

	ref, err := adapter.CreateSession(ctx, inst.ID, agents.CreateSessionOptions{})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	var nativeID string
	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{
		Text: "hello",
		OnNativeSessionBound: func(id string) error {
			nativeID = id
			return nil
		},
	}); err != nil {
		t.Fatalf("start under a terminal: %v", err)
	}
	if nativeID == "" {
		t.Fatal("init must report a conversation id")
	}
}
