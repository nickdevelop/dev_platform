package agy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"devplatform/internal/core/agents"
)

func TestAdapterCapabilitiesDeclared(t *testing.T) {
	adapter := New(Options{})
	caps := adapter.Capabilities()

	if !caps.Streaming {
		t.Error("Streaming must be true")
	}
	if caps.SessionDiscovery {
		t.Error("SessionDiscovery must be false")
	}
	if !caps.SessionContinue {
		t.Error("SessionContinue must be true")
	}
	if !caps.Stop {
		t.Error("Stop must be true")
	}
	if !caps.ModelSelection {
		t.Error("ModelSelection must be true")
	}
	if !caps.ToolCallEvents {
		t.Error("ToolCallEvents must be true")
	}
	if !caps.ToolConfirmation {
		t.Error("ToolConfirmation must be true")
	}
	if !caps.Interrupt {
		t.Error("Interrupt must be true")
	}
	if !caps.SessionHistory {
		t.Error("SessionHistory must be true")
	}
}

func TestAdapterLifecycle(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	seq := 0
	adapter := New(Options{
		NewID: func() (string, error) {
			seq++
			return "test-id-1", nil
		},
		Now: func() time.Time {
			return time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
		},
	})

	// Start instance
	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{
		Directory: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	if inst.ID != "test-id-1" || inst.Backend != agents.BackendAgy || inst.Status != agents.InstanceRunning {
		t.Fatalf("unexpected instance: %+v", inst)
	}

	// Create session
	ref, err := adapter.CreateSession(ctx, inst.ID, agents.CreateSessionOptions{
		Title: "New AGY Session",
		Model: "gemini-3.8-flash-high",
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if ref.Backend != agents.BackendAgy || ref.InstanceID != inst.ID || ref.Title != "New AGY Session" {
		t.Fatalf("unexpected session ref: %+v", ref)
	}

	// Continue session
	contRef, err := adapter.ContinueSession(ctx, *ref)
	if err != nil {
		t.Fatalf("ContinueSession: %v", err)
	}
	if contRef.SessionID != ref.SessionID || contRef.Title != "New AGY Session" {
		t.Fatalf("unexpected continued ref: %+v", contRef)
	}

	// Subscribe
	subCh, err := adapter.Subscribe(ctx, inst.ID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if subCh == nil {
		t.Fatal("expected non-nil subscriber channel")
	}

	// Stop instance
	if err := adapter.StopInstance(ctx, inst.ID); err != nil {
		t.Fatalf("StopInstance: %v", err)
	}

	// After stop, creating session on stopped instance should fail
	_, err = adapter.CreateSession(ctx, inst.ID, agents.CreateSessionOptions{})
	if err == nil {
		t.Fatal("expected error creating session on stopped instance")
	}
}

func TestAgyPermissionReplier(t *testing.T) {
	executable := writeFakeAgy(t, `python3 -c '
import sys, json
for line in sys.stdin:
    req = json.loads(line)
    method = req.get("method")
    rid = req.get("id")
    if method == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":1,"authMethods":[]}}), flush=True)
    elif method == "session/new":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"sessionId":"sess-perm"}}), flush=True)
    elif method == "session/set_mode":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{}}), flush=True)
    elif method == "session/prompt":
        print(json.dumps({
            "jsonrpc":"2.0",
            "id":42,
            "method":"session/request_permission",
            "params":{
                "sessionId":"sess-perm",
                "toolCall":{"toolCallId":"tc-1","title":"Run Command"},
                "options":[
                    {"optionId":"opt-allow","name":"Allow","kind":"allow_once"},
                    {"optionId":"opt-reject","name":"Reject","kind":"reject_once"}
                ]
            }
        }), flush=True)
        _ = sys.stdin.readline()
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)
	ctx := context.Background()
	t.Setenv("HOME", t.TempDir())
	adapter := New(Options{
		Executable:     executable,
		PermissionMode: func() string { return PermissionModeConfirm },
		StartTimeout:   5 * time.Second,
	})
	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	defer adapter.StopInstance(ctx, inst.ID)

	sub, err := adapter.Subscribe(ctx, inst.ID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	ref, err := adapter.CreateSession(ctx, inst.ID, agents.CreateSessionOptions{PermissionMode: PermissionModeConfirm})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	perms, err := adapter.ListPermissions(ctx, *ref)
	if err != nil {
		t.Fatalf("ListPermissions: %v", err)
	}
	if len(perms) != 0 {
		t.Fatalf("expected 0 permissions, got %d", len(perms))
	}

	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{Text: "run"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	var permID string
	timeout := time.After(2 * time.Second)
	for permID == "" {
		select {
		case ev := <-sub:
			if ev.Type == agents.EventInteraction && ev.Interaction.Phase == agents.InteractionRequested {
				permID = ev.Interaction.ID
			}
		case <-timeout:
			t.Fatal("timed out waiting for permission request")
		}
	}

	perms, err = adapter.ListPermissions(ctx, *ref)
	if err != nil {
		t.Fatalf("ListPermissions: %v", err)
	}
	if len(perms) != 1 || perms[0].ID != permID {
		t.Fatalf("expected 1 pending permission for %q, got %+v", permID, perms)
	}

	if err := adapter.ReplyPermission(ctx, *ref, permID, "once", ""); err != nil {
		t.Fatalf("ReplyPermission: %v", err)
	}

	perms, err = adapter.ListPermissions(ctx, *ref)
	if err != nil {
		t.Fatalf("ListPermissions: %v", err)
	}
	if len(perms) != 0 {
		t.Fatalf("expected 0 permissions after resolution, got %d", len(perms))
	}
}

func TestAdapterDetectTurn(t *testing.T) {
	executable := writeFakeAgy(t, `python3 -c '
import sys, json
prompt_id = None
for line in sys.stdin:
    req = json.loads(line)
    method = req.get("method")
    rid = req.get("id")
    if method == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":1,"authMethods":[]}}), flush=True)
    elif method == "session/new":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"sessionId":"sess-detect-1"}}), flush=True)
    elif method == "session/set_mode":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{}}), flush=True)
    elif method == "session/prompt":
        prompt_id = rid
        # Emit a chunk so the test knows the prompt is actively running on the server.
        print(json.dumps({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-detect-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"working"}}}}), flush=True)
    elif method == "session/cancel":
        if prompt_id is not None:
            print(json.dumps({"jsonrpc":"2.0","id":prompt_id,"result":{"stopReason":"cancelled"}}), flush=True)
'`)
	ctx := context.Background()
	adapter := newPendingTestAdapter(t, executable, 5*time.Second)

	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{
		Directory: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	defer adapter.StopInstance(ctx, inst.ID)

	sub, err := adapter.Subscribe(ctx, inst.ID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	ref, err := adapter.CreateSession(ctx, inst.ID, agents.CreateSessionOptions{})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Before child exists -> false
	running, err := adapter.DetectTurn(ctx, *ref)
	if err != nil {
		t.Fatalf("DetectTurn without child: %v", err)
	}
	if running {
		t.Errorf("DetectTurn without child = true, want false")
	}

	// 2. While prompt is running -> true
	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{Text: "work"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	// Wait until the fake agy confirms receipt of session/prompt.
	timeout := time.After(2 * time.Second)
	for {
		select {
		case ev := <-sub:
			if ev.Type == agents.EventMessage && ev.Message.Text == "working" {
				goto checkRunning
			}
		case <-timeout:
			t.Fatal("timed out waiting for prompt processing chunk")
		}
	}

checkRunning:
	running, err = adapter.DetectTurn(ctx, *ref)
	if err != nil {
		t.Fatalf("DetectTurn with running child: %v", err)
	}
	if !running {
		t.Errorf("DetectTurn with running child = false, want true")
	}

	// 3. Interrupt and wait for turn to finish -> false
	if err := adapter.Interrupt(ctx, *ref); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	timeout = time.After(2 * time.Second)
	for {
		select {
		case ev := <-sub:
			if ev.Type == agents.EventTurn && ev.Turn.Phase == agents.TurnEnded {
				goto checkIdle
			}
		case <-timeout:
			t.Fatal("timed out waiting for TurnEnded")
		}
	}
checkIdle:
	// Yield briefly for defer in sendTurn goroutine to clear turnRunning.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		running, err = adapter.DetectTurn(ctx, *ref)
		if err == nil && !running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("DetectTurn with idle child: %v", err)
	}
	if running {
		t.Errorf("DetectTurn with idle child = true, want false")
	}

	// 4. Validation errors
	invalidRef := *ref
	invalidRef.Backend = "unknown"
	if _, err := adapter.DetectTurn(ctx, invalidRef); err == nil {
		t.Errorf("expected error for mismatched backend")
	}
}

func TestAgySharedArgsModesAndMCPAutoInjected(t *testing.T) {
	args := buildChildArgs()
	if len(args) != 2 || args[0] != "acp" || args[1] != "--stdio" {
		t.Fatalf("buildChildArgs() = %v, want [acp --stdio]", args)
	}

	var _ agents.MCPAutoInjector = (*Adapter)(nil)
	var asAny any = New(Options{})
	if _, ok := asAny.(agents.MCPConfigSyncer); ok {
		t.Fatal("agy adapter must not implement MCPConfigSyncer after switching to ACP session injection")
	}

	adapter := New(Options{
		ResolveMCPGateway: func(context.Context) (agents.MCPGatewayConfig, bool, error) {
			return agents.MCPGatewayConfig{ServerName: "dev_platform", URL: "http://127.0.0.1:18080/mcp"}, true, nil
		},
	})
	if !adapter.MCPAutoInjected() {
		t.Fatal("expected agy adapter MCPAutoInjected() = true when ResolveMCPGateway is set")
	}
}

func TestAgyListModelsAndConfirmModeMapping(t *testing.T) {
	modeLog := filepath.Join(t.TempDir(), "modes.log")
	executable := writeFakeAgy(t, `python3 -c '
import sys, json
count = 0
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    p = req.get("params", {})
    if m == "initialize":
        print(json.dumps({
            "jsonrpc":"2.0","id":rid,
            "result":{
                "protocolVersion":1,"authMethods":[],
                "agentCapabilities":{"promptCapabilities":{"image":True},"sessionCapabilities":{"close":{}}}
            }
        }), flush=True)
    elif m == "session/new":
        count += 1
        print(json.dumps({
            "jsonrpc":"2.0","id":rid,
            "result":{
                "sessionId":"agy-s-" + str(count),
                "configOptions":[
                    {
                        "id":"model","name":"Model","category":"model","type":"select","currentValue":"gemini-4-hydrogen",
                        "options":[{"value":"gemini-4-hydrogen","name":"Gemini 4 Hydrogen"}]
                    },
                    {
                        "id":"thought_level","name":"Thinking Level","category":"thought_level","type":"select","currentValue":"high",
                        "options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]
                    }
                ]
            }
        }), flush=True)
    elif m == "session/set_mode":
        with open("`+modeLog+`", "a") as f:
            f.write(p.get("modeId", "") + "\n")
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{}}), flush=True)
    elif m == "session/close":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{}}), flush=True)
    elif m == "session/prompt":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)
	ctx := context.Background()
	adapter := newPendingTestAdapter(t, executable, 5*time.Second)
	defer adapter.Close(ctx)

	models, err := adapter.ListModels(ctx, "")
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 1 || models[0].ID != "gemini-4-hydrogen" || len(models[0].Variants) != 2 {
		t.Fatalf("unexpected models from ACP probe: %+v", models)
	}

	inst, _ := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
	sub, _ := adapter.Subscribe(ctx, inst.ID)
	ref, _ := adapter.CreateSession(ctx, inst.ID, agents.CreateSessionOptions{PermissionMode: PermissionModeConfirm})
	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{Text: "hi"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	timeout := time.After(2 * time.Second)
	for {
		select {
		case ev := <-sub:
			if ev.Type == agents.EventTurn && ev.Turn != nil && ev.Turn.Phase == agents.TurnEnded {
				goto verifyMode
			}
		case <-timeout:
			t.Fatal("timed out waiting for TurnEnded")
		}
	}
verifyMode:
	raw, err := os.ReadFile(modeLog)
	if err != nil {
		t.Fatalf("read modeLog: %v", err)
	}
	if strings.TrimSpace(string(raw)) != "default" {
		t.Fatalf("confirm mode mapped to %q, want default", strings.TrimSpace(string(raw)))
	}
}
