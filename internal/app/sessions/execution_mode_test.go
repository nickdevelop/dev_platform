package sessions

import (
	"context"
	"errors"
	"testing"

	"devplatform/internal/core/agents"
)

func TestExecutionModeGatedByPlanModeCapability(t *testing.T) {
	env := newTestEnv(t)
	defer env.svc.Close()

	// When backend does not declare Capabilities.PlanMode, setting executionMode must fail with ErrUnsupportedCapability.
	env.fake.mu.Lock()
	env.fake.caps.PlanMode = false
	env.fake.createRef = &agents.SessionRef{
		InstanceID: env.instanceID,
		Backend:    agents.BackendPi,
		SessionID:  "native-no-plan",
	}
	env.fake.mu.Unlock()

	if _, err := env.svc.CreateWithOptions(context.Background(), CreateOptions{
		ProjectID:     env.projectID,
		Backend:       agents.BackendPi,
		ExecutionMode: "plan",
	}); !errors.Is(err, ErrUnsupportedCapability) {
		t.Fatalf("CreateWithOptions without PlanMode capability = %v, want ErrUnsupportedCapability", err)
	}

	// Enable PlanMode capability and verify create + send round-trip and persistence.
	env.fake.mu.Lock()
	env.fake.caps.PlanMode = true
	env.fake.createRef = &agents.SessionRef{
		InstanceID: env.instanceID,
		Backend:    agents.BackendPi,
		SessionID:  "native-with-plan",
	}
	env.fake.mu.Unlock()

	created, err := env.svc.CreateWithOptions(context.Background(), CreateOptions{
		ProjectID:     env.projectID,
		Backend:       agents.BackendPi,
		Message:       "制定方案",
		ExecutionMode: "plan",
	})
	if err != nil {
		t.Fatalf("CreateWithOptions with PlanMode: %v", err)
	}
	if created.Session.ExecutionMode != "plan" {
		t.Fatalf("created ExecutionMode = %q, want plan", created.Session.ExecutionMode)
	}

	// Subsequent SendWithOptions without explicit mode preserves persisted "plan".
	if _, err := env.svc.Send(context.Background(), env.projectID, created.Session.ID, "补充详情", ""); err != nil {
		t.Fatalf("Send preserving plan: %v", err)
	}

	// Explicit switch to "build" updates persisted executionMode and forwards it.
	updated, err := env.svc.SendWithOptions(context.Background(), env.projectID, created.Session.ID, SendOptions{
		Text:          "开始执行",
		ExecutionMode: "build",
	})
	if err != nil {
		t.Fatalf("SendWithOptions build: %v", err)
	}
	if updated.ExecutionMode != "build" {
		t.Fatalf("updated ExecutionMode = %q, want build", updated.ExecutionMode)
	}

	env.fake.mu.Lock()
	defer env.fake.mu.Unlock()
	if len(env.fake.createOpts) != 1 || env.fake.createOpts[0].ExecutionMode != "plan" {
		t.Fatalf("createOpts = %+v, want ExecutionMode=plan", env.fake.createOpts)
	}
	if len(env.fake.sends) != 3 ||
		env.fake.sends[0].ExecutionMode != "plan" ||
		env.fake.sends[1].ExecutionMode != "plan" ||
		env.fake.sends[2].ExecutionMode != "build" {
		t.Fatalf("forwarded sends executionModes = [%q, %q, %q], want [plan, plan, build]",
			env.fake.sends[0].ExecutionMode, env.fake.sends[1].ExecutionMode, env.fake.sends[2].ExecutionMode)
	}
}
