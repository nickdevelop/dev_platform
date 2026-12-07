package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"

	"devplatform/internal/core/agents"
)

func writeFakeACPBinary(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-acp")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0755); err != nil {
		t.Fatalf("write fake acp binary: %v", err)
	}
	return path
}

func newTestACPAdapter(t *testing.T, executable string, optsModifier func(*Options)) *Adapter {
	t.Helper()
	opts := Options{
		Backend:               agents.BackendAgy,
		Executable:            executable,
		DefaultPermissionMode: PermissionModeConfirm,
		StartTimeout:          5 * time.Second,
		Now:                   func() time.Time { return time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC) },
		BuildArgs: func(spec SessionLaunchSpec) []string {
			return []string{"acp", "--stdio"}
		},
	}
	if optsModifier != nil {
		optsModifier(&opts)
	}
	return New(opts)
}

func TestCapabilitiesAndOverride(t *testing.T) {
	a := New(Options{
		Backend: agents.BackendAgy,
		ListModelsHook: func(context.Context, string) ([]agents.ModelInfo, error) {
			return nil, nil
		},
		CapabilitiesOverride: func(base agents.Capabilities) agents.Capabilities {
			base.SessionHistory = true
			return base
		},
	})
	caps := a.Capabilities()
	if !caps.Streaming || !caps.SessionContinue || !caps.Stop || !caps.ModelSelection || !caps.ToolCallEvents || !caps.ToolConfirmation || !caps.Interrupt || !caps.SessionHistory {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
	if caps.SessionDiscovery || caps.RawEvents {
		t.Fatalf("unexpected extra capabilities: %+v", caps)
	}
}

func TestClientCapabilitiesDisabledAndInboundRejected(t *testing.T) {
	capturePath := filepath.Join(t.TempDir(), "init.json")
	fsErrPath := filepath.Join(t.TempDir(), "fs_err.txt")

	exe := writeFakeACPBinary(t, `python3 -c '
import sys, json
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if m == "initialize":
        with open("`+capturePath+`", "w") as f:
            json.dump(req.get("params", {}), f)
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":1,"authMethods":[]}}), flush=True)
    elif m == "session/new":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"sessionId":"s-cap-1"}}), flush=True)
    elif m == "session/prompt":
        # Probe client with fs/read_text_file; client must reply -32601 Method not found.
        print(json.dumps({"jsonrpc":"2.0","id":99,"method":"fs/read_text_file","params":{"sessionId":"s-cap-1","path":"/etc/passwd"}}), flush=True)
        resp_line = sys.stdin.readline()
        resp = json.loads(resp_line)
        with open("`+fsErrPath+`", "w") as f:
            json.dump(resp.get("error"), f)
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)
	adapter := newTestACPAdapter(t, exe, nil)
	ctx := context.Background()
	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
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
	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{Text: "check caps"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	timeout := time.After(3 * time.Second)
	for {
		select {
		case ev := <-sub:
			if ev.Type == agents.EventTurn && ev.Turn.Phase == agents.TurnEnded {
				goto verify
			}
		case <-timeout:
			t.Fatal("timed out waiting for turn end")
		}
	}

verify:
	initData, err := os.ReadFile(capturePath)
	if err != nil {
		t.Fatalf("read init capture: %v", err)
	}
	if strings.Contains(string(initData), `"readTextFile":true`) || strings.Contains(string(initData), `"terminal":true`) {
		t.Fatalf("clientCapabilities must not advertise FS or Terminal: %s", initData)
	}
	errData, err := os.ReadFile(fsErrPath)
	if err != nil {
		t.Fatalf("read fs error capture: %v", err)
	}
	if !strings.Contains(string(errData), "-32601") {
		t.Fatalf("expected -32601 Method not found for fs/read_text_file, got %s", errData)
	}
}

func TestInterruptNotificationAndCancelOutcome(t *testing.T) {
	cancelNotifReceived := filepath.Join(t.TempDir(), "cancel.txt")
	exe := writeFakeACPBinary(t, `python3 -c '
import sys, json
prompt_id = None
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if m == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":1,"authMethods":[]}}), flush=True)
    elif m == "session/new":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"sessionId":"s-cancel"}}), flush=True)
    elif m == "session/prompt":
        prompt_id = rid
        print(json.dumps({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-cancel","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"working"}}}}), flush=True)
    elif m == "session/cancel":
        # Verify ACP spec: session/cancel is a notification (no id).
        with open("`+cancelNotifReceived+`", "w") as f:
            f.write("has_id=" + str(rid is not None))
        if prompt_id is not None:
            print(json.dumps({"jsonrpc":"2.0","id":prompt_id,"result":{"stopReason":"cancelled"}}), flush=True)
'`)
	adapter := newTestACPAdapter(t, exe, nil)
	ctx := context.Background()
	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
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
	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{Text: "long task"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	// Wait until the server confirms session/prompt arrived before sending session/cancel.
	timeout := time.After(2 * time.Second)
	for {
		select {
		case ev := <-sub:
			if ev.Type == agents.EventMessage && ev.Message.Text == "working" {
				goto doInterrupt
			}
		case <-timeout:
			t.Fatal("timed out waiting for prompt processing chunk")
		}
	}

doInterrupt:
	if err := adapter.Interrupt(ctx, *ref); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}

	timeout = time.After(2 * time.Second)
	for {
		select {
		case ev := <-sub:
			if ev.Type == agents.EventTurn && ev.Turn.Phase == agents.TurnEnded {
				if ev.Turn.Outcome != agents.TurnCancelled {
					t.Fatalf("Outcome = %q, want cancelled", ev.Turn.Outcome)
				}
				got, _ := os.ReadFile(cancelNotifReceived)
				if string(got) != "has_id=False" {
					t.Fatalf("session/cancel must be notification without id, got %q", string(got))
				}
				return
			}
		case <-timeout:
			t.Fatal("timed out waiting for TurnCancelled")
		}
	}
}

func TestSessionPermissionModePassthrough(t *testing.T) {
	exe := writeFakeACPBinary(t, `python3 -c '
import sys, json
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if m == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":1,"authMethods":[]}}), flush=True)
    elif m == "session/new":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"sessionId":"s-perm"}}), flush=True)
    elif m == "session/set_mode":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{}}), flush=True)
    elif m == "session/prompt":
        print(json.dumps({
            "jsonrpc":"2.0",
            "id":77,
            "method":"session/request_permission",
            "params":{
                "sessionId":"s-perm",
                "toolCall":{"toolCallId":"tc-1","title":"Write file"},
                "options":[
                    {"optionId":"allow-1","name":"Allow","kind":"allow_once"},
                    {"optionId":"reject-1","name":"Reject","kind":"reject_once"}
                ]
            }
        }), flush=True)
        resp = json.loads(sys.stdin.readline())
        outcome = resp.get("result", {}).get("outcome", {})
        opt = outcome.get("optionId", "")
        print(json.dumps({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s-perm","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"chosen:" + opt}}}}), flush=True)
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)
	// Global mode is auto, but CreateSession overrides to confirm.
	adapter := newTestACPAdapter(t, exe, func(o *Options) {
		o.ResolvePermissionMode = func() string { return PermissionModeAuto }
	})
	ctx := context.Background()
	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	defer adapter.StopInstance(ctx, inst.ID)

	sub, err := adapter.Subscribe(ctx, inst.ID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	ref, err := adapter.CreateSession(ctx, inst.ID, agents.CreateSessionOptions{
		PermissionMode: PermissionModeConfirm,
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{Text: "turn 1"}); err != nil {
		t.Fatalf("SendMessage 1: %v", err)
	}

	// Turn 1 must block on EventInteraction permission request because session mode is confirm.
	var permID string
	timeout := time.After(2 * time.Second)
	for permID == "" {
		select {
		case ev := <-sub:
			if ev.Type == agents.EventInteraction && ev.Interaction.Phase == agents.InteractionRequested {
				permID = ev.Interaction.ID
			}
		case <-timeout:
			t.Fatal("expected permission request when session PermissionMode=confirm")
		}
	}

	if err := adapter.ReplyPermission(ctx, *ref, permID, "reject", ""); err != nil {
		t.Fatalf("ReplyPermission: %v", err)
	}

	var turn1Text string
	timeout = time.After(2 * time.Second)
	for {
		select {
		case ev := <-sub:
			if ev.Type == agents.EventMessage && ev.Message.Final {
				turn1Text = ev.Message.Text
			}
			if ev.Type == agents.EventTurn && ev.Turn.Phase == agents.TurnEnded {
				goto turn2
			}
		case <-timeout:
			t.Fatal("timed out waiting for turn 1 end")
		}
	}

turn2:
	if turn1Text != "chosen:reject-1" {
		t.Fatalf("turn 1 text = %q, want chosen:reject-1", turn1Text)
	}

	// Turn 2 overrides PermissionMode to auto on the same live child -> auto-approves immediately.
	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{
		Text:           "turn 2",
		PermissionMode: PermissionModeAuto,
	}); err != nil {
		t.Fatalf("SendMessage 2: %v", err)
	}

	var turn2Text string
	timeout = time.After(2 * time.Second)
	for {
		select {
		case ev := <-sub:
			if ev.Type == agents.EventInteraction && ev.Interaction.Phase == agents.InteractionRequested {
				t.Fatalf("unexpected permission card in auto turn: %+v", ev)
			}
			if ev.Type == agents.EventMessage && ev.Message.Final {
				turn2Text = ev.Message.Text
			}
			if ev.Type == agents.EventTurn && ev.Turn.Phase == agents.TurnEnded {
				if turn2Text != "chosen:allow-1" {
					t.Fatalf("turn 2 text = %q, want chosen:allow-1", turn2Text)
				}
				return
			}
		case <-timeout:
			t.Fatal("timed out waiting for turn 2 end")
		}
	}
}

func TestMCPServersAndSystemPromptInjection(t *testing.T) {
	newReqPath := filepath.Join(t.TempDir(), "new_req.json")
	exe := writeFakeACPBinary(t, `python3 -c '
import sys, json
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if m == "initialize":
        print(json.dumps({
            "jsonrpc":"2.0",
            "id":rid,
            "result":{
                "protocolVersion":1,
                "authMethods":[],
                "agentCapabilities":{
                    "mcpCapabilities":{"http":True},
                    "sessionCapabilities":{"systemPrompt":{}}
                }
            }
        }), flush=True)
    elif m == "session/new":
        with open("`+newReqPath+`", "w") as f:
            json.dump(req.get("params", {}), f)
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"sessionId":"s-mcp"}}), flush=True)
    elif m == "session/prompt":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)
	adapter := newTestACPAdapter(t, exe, func(o *Options) {
		o.BuildMCPServers = func(ctx context.Context, spec SessionLaunchSpec) ([]acpsdk.McpServer, error) {
			return []acpsdk.McpServer{{
				Http: &acpsdk.McpServerHttpInline{
					Name: "dev_platform",
					Type: "http",
					Url:  "http://127.0.0.1:18080/mcp",
				},
			}}, nil
		}
		o.BuildSystemPrompt = func(ctx context.Context, spec SessionLaunchSpec) (*SystemPromptSpec, error) {
			return &SystemPromptSpec{
				Mode: acpsdk.SystemPromptModeAppend,
				Text: "Follow project rules.",
			}, nil
		}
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
	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{Text: "hello"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	raw, err := os.ReadFile(newReqPath)
	if err != nil {
		t.Fatalf("read new_req.json: %v", err)
	}
	s := string(raw)
	if !strings.Contains(s, "dev_platform") || !strings.Contains(s, "Follow project rules.") {
		t.Fatalf("expected mcpServers and systemPrompt in session/new, got %s", s)
	}
}

func TestSessionLoadSuppressesReplayUpdates(t *testing.T) {
	exe := writeFakeACPBinary(t, `python3 -c '
import sys, json
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if m == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":1,"authMethods":[],"agentCapabilities":{"loadSession":True}}}), flush=True)
    elif m == "session/load":
        # Replay historical update before responding to session/load.
        print(json.dumps({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"existing-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"OLD_HISTORY"}}}}), flush=True)
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{}}), flush=True)
    elif m == "session/prompt":
        print(json.dumps({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"existing-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"LIVE_REPLY"}}}}), flush=True)
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)
	adapter := newTestACPAdapter(t, exe, nil)
	ctx := context.Background()
	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	defer adapter.StopInstance(ctx, inst.ID)

	sub, err := adapter.Subscribe(ctx, inst.ID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	ref, err := adapter.ContinueSession(ctx, agents.SessionRef{
		InstanceID: inst.ID,
		Backend:    agents.BackendAgy,
		SessionID:  "existing-1",
	})
	if err != nil {
		t.Fatalf("ContinueSession: %v", err)
	}

	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{Text: "continue"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	timeout := time.After(2 * time.Second)
	for {
		select {
		case ev := <-sub:
			if ev.Type == agents.EventMessage && strings.Contains(ev.Message.Text, "OLD_HISTORY") {
				t.Fatalf("session/load replay leaked into live stream: %+v", ev)
			}
			if ev.Type == agents.EventMessage && ev.Message.Final {
				if ev.Message.Text != "LIVE_REPLY" {
					t.Fatalf("final text = %q, want LIVE_REPLY", ev.Message.Text)
				}
			}
			if ev.Type == agents.EventTurn && ev.Turn.Phase == agents.TurnEnded {
				return
			}
		case <-timeout:
			t.Fatal("timed out waiting for turn end")
		}
	}
}

func TestStartTimeoutReapsChild(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	exe := writeFakeACPBinary(t, `echo $$ > "`+pidFile+`"
sleep 30`)
	adapter := newTestACPAdapter(t, exe, func(o *Options) {
		o.StartTimeout = 200 * time.Millisecond
	})
	ctx := context.Background()
	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	defer adapter.Close(ctx)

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
		t.Fatalf("child %d survives failed start (kill(0) = %v), want ESRCH", pid, err)
	}
}

func TestAbruptExitEmitsTurnFailedAndError(t *testing.T) {
	exe := writeFakeACPBinary(t, `python3 -c '
import sys, json
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if m == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":1,"authMethods":[]}}), flush=True)
    elif m == "session/new":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"sessionId":"s-crash"}}), flush=True)
    elif m == "session/prompt":
        sys.exit(1)
'`)
	adapter := newTestACPAdapter(t, exe, nil)
	ctx := context.Background()
	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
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
	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{Text: "crash"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	var sawFailedTurn, sawErrorEvent bool
	timeout := time.After(2 * time.Second)
	for !(sawFailedTurn && sawErrorEvent) {
		select {
		case ev := <-sub:
			if ev.Type == agents.EventTurn && ev.Turn.Phase == agents.TurnEnded && ev.Turn.Outcome == agents.TurnFailed {
				sawFailedTurn = true
			}
			if ev.Type == agents.EventError {
				sawErrorEvent = true
			}
		case <-timeout:
			t.Fatalf("timed out waiting for TurnFailed (%v) and EventError (%v)", sawFailedTurn, sawErrorEvent)
		}
	}
}

func TestModelSelectionConfigOptionAndLegacyFallback(t *testing.T) {
	// 1. Standard ACP 1.32.0 agent with configOptions category="model" -> uses session/set_config_option.
	cfgCapture := filepath.Join(t.TempDir(), "set_cfg.json")
	exeCfg := writeFakeACPBinary(t, `python3 -c '
import sys, json
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if m == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":1,"authMethods":[]}}), flush=True)
    elif m == "session/new":
        print(json.dumps({
            "jsonrpc":"2.0",
            "id":rid,
            "result":{
                "sessionId":"s-cfg",
                "configOptions":[{
                    "id":"model_opt",
                    "name":"Model",
                    "category":"model",
                    "type":"select",
                    "currentValue":"default",
                    "options":[{"value":"default","name":"Default"},{"value":"fast","name":"Fast"}]
                }]
            }
        }), flush=True)
    elif m == "session/set_config_option":
        with open("`+cfgCapture+`", "w") as f:
            json.dump(req.get("params", {}), f)
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"configOptions":[]}}), flush=True)
    elif m == "session/prompt":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)
	adapterCfg := newTestACPAdapter(t, exeCfg, nil)
	ctx := context.Background()
	inst1, err := adapterCfg.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	defer adapterCfg.StopInstance(ctx, inst1.ID)
	ref1, _ := adapterCfg.CreateSession(ctx, inst1.ID, agents.CreateSessionOptions{Model: "fast"})
	if err := adapterCfg.SendMessage(ctx, *ref1, agents.SendMessageRequest{Text: "hi"}); err != nil {
		t.Fatalf("SendMessage cfg: %v", err)
	}
	cfgData, err := os.ReadFile(cfgCapture)
	if err != nil {
		t.Fatalf("read set_cfg.json: %v", err)
	}
	var cfgParams struct {
		ConfigID string `json:"configId"`
		Value    string `json:"value"`
	}
	if err := json.Unmarshal(cfgData, &cfgParams); err != nil {
		t.Fatalf("unmarshal set_cfg.json: %v", err)
	}
	if cfgParams.ConfigID != "model_opt" || cfgParams.Value != "fast" {
		t.Fatalf("expected session/set_config_option with model_opt=fast, got %+v", cfgParams)
	}

	// 2. Legacy ACP agent returning -32601 on session/set_config_option -> falls back to session/set_model.
	legacyCapture := filepath.Join(t.TempDir(), "set_model.json")
	exeLegacy := writeFakeACPBinary(t, `python3 -c '
import sys, json
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if m == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":1,"authMethods":[]}}), flush=True)
    elif m == "session/new":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"sessionId":"s-legacy"}}), flush=True)
    elif m == "session/set_config_option":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"error":{"code":-32601,"message":"Method not found"}}), flush=True)
    elif m == "session/set_model":
        with open("`+legacyCapture+`", "w") as f:
            json.dump(req.get("params", {}), f)
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{}}), flush=True)
    elif m == "session/prompt":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)
	adapterLegacy := newTestACPAdapter(t, exeLegacy, nil)
	inst2, err := adapterLegacy.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	defer adapterLegacy.StopInstance(ctx, inst2.ID)
	ref2, _ := adapterLegacy.CreateSession(ctx, inst2.ID, agents.CreateSessionOptions{Model: "gemini-2.5"})
	if err := adapterLegacy.SendMessage(ctx, *ref2, agents.SendMessageRequest{Text: "hi"}); err != nil {
		t.Fatalf("SendMessage legacy: %v", err)
	}
	legacyData, err := os.ReadFile(legacyCapture)
	if err != nil {
		t.Fatalf("read set_model.json: %v", err)
	}
	var legacyParams struct {
		SessionID string `json:"sessionId"`
		ModelID   string `json:"modelId"`
	}
	if err := json.Unmarshal(legacyData, &legacyParams); err != nil {
		t.Fatalf("unmarshal set_model.json: %v", err)
	}
	if legacyParams.ModelID != "gemini-2.5" {
		t.Fatalf("expected fallback session/set_model with gemini-2.5, got %+v", legacyParams)
	}
}

func TestSharedGlobalProcessMultiplexesWorkspacesAndModes(t *testing.T) {
	pidLog := filepath.Join(t.TempDir(), "pids.log")
	newLog := filepath.Join(t.TempDir(), "new.log")
	closeLog := filepath.Join(t.TempDir(), "close.log")

	exe := writeFakeACPBinary(t, `python3 -c '
import os, sys, json
with open("`+pidLog+`", "a") as f:
    f.write(str(os.getpid()) + "\n")
count = 0
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    p = req.get("params", {})
    if m == "initialize":
        print(json.dumps({
            "jsonrpc":"2.0","id":rid,
            "result":{"protocolVersion":1,"authMethods":[],"agentCapabilities":{"sessionCapabilities":{"close":{}}}}
        }), flush=True)
    elif m == "session/new":
        count += 1
        sid = "sess-" + str(count)
        with open("`+newLog+`", "a") as f:
            f.write(sid + "|" + p.get("cwd", "") + "\n")
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"sessionId":sid}}), flush=True)
    elif m == "session/set_mode":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{}}), flush=True)
    elif m == "session/close":
        with open("`+closeLog+`", "a") as f:
            f.write(p.get("sessionId", "") + "\n")
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{}}), flush=True)
    elif m == "session/prompt":
        sid = p.get("sessionId", "")
        print(json.dumps({
            "jsonrpc":"2.0","id":100+count,
            "method":"session/request_permission",
            "params":{
                "sessionId":sid,
                "toolCall":{"toolCallId":"tc-"+sid,"title":"Action "+sid},
                "options":[
                    {"optionId":"allow-1","name":"Allow","kind":"allow_once"},
                    {"optionId":"reject-1","name":"Reject","kind":"reject_once"}
                ]
            }
        }), flush=True)
        resp = json.loads(sys.stdin.readline())
        opt = resp.get("result", {}).get("outcome", {}).get("optionId", "")
        print(json.dumps({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":sid,"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":sid+":"+opt}}}}), flush=True)
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)
	adapter := newTestACPAdapter(t, exe, nil)
	ctx := context.Background()
	defer adapter.Close(ctx)

	dir1 := t.TempDir()
	dir2 := t.TempDir()
	inst1, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: dir1})
	if err != nil {
		t.Fatalf("StartInstance 1: %v", err)
	}
	inst2, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: dir2})
	if err != nil {
		t.Fatalf("StartInstance 2: %v", err)
	}
	sub1, _ := adapter.Subscribe(ctx, inst1.ID)
	sub2, _ := adapter.Subscribe(ctx, inst2.ID)

	ref1, _ := adapter.CreateSession(ctx, inst1.ID, agents.CreateSessionOptions{PermissionMode: PermissionModeConfirm})
	ref2, _ := adapter.CreateSession(ctx, inst2.ID, agents.CreateSessionOptions{PermissionMode: PermissionModeAuto})

	if err := adapter.SendMessage(ctx, *ref1, agents.SendMessageRequest{Text: "one"}); err != nil {
		t.Fatalf("SendMessage 1: %v", err)
	}
	// Session 1 must ask for permission (confirm).
	var permID string
	select {
	case ev := <-sub1:
		for permID == "" {
			if ev.Type == agents.EventInteraction && ev.Interaction.Phase == agents.InteractionRequested {
				permID = ev.Interaction.ID
				break
			}
			ev = <-sub1
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for session 1 permission")
	}
	_ = adapter.ReplyPermission(ctx, *ref1, permID, "once", "")

	var text1 string
	for text1 == "" {
		select {
		case ev := <-sub1:
			if ev.Type == agents.EventMessage && ev.Message.Final {
				text1 = ev.Message.Text
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for session 1 reply")
		}
	}
	if text1 != "sess-1:allow-1" {
		t.Fatalf("session 1 text = %q, want sess-1:allow-1", text1)
	}

	// Stopping inst1 closes sess-1 via session/close without killing the shared process.
	if err := adapter.StopInstance(ctx, inst1.ID); err != nil {
		t.Fatalf("StopInstance 1: %v", err)
	}

	// Session 2 runs on the SAME shared process in dir2 with auto permission.
	if err := adapter.SendMessage(ctx, *ref2, agents.SendMessageRequest{Text: "two"}); err != nil {
		t.Fatalf("SendMessage 2: %v", err)
	}
	var text2 string
	for text2 == "" {
		select {
		case ev := <-sub2:
			if ev.Type == agents.EventInteraction && ev.Interaction.Phase == agents.InteractionRequested {
				t.Fatalf("session 2 must auto-approve, got %+v", ev)
			}
			if ev.Type == agents.EventMessage && ev.Message.Final {
				text2 = ev.Message.Text
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for session 2 reply")
		}
	}
	if text2 != "sess-2:allow-1" {
		t.Fatalf("session 2 text = %q, want sess-2:allow-1", text2)
	}

	pidLines := strings.Split(strings.TrimSpace(mustReadFile(t, pidLog)), "\n")
	if len(pidLines) != 1 {
		t.Fatalf("expected 1 shared process launch across workspaces, got %d (%v)", len(pidLines), pidLines)
	}
	newContent := mustReadFile(t, newLog)
	if !strings.Contains(newContent, "sess-1|"+dir1) || !strings.Contains(newContent, "sess-2|"+dir2) {
		t.Fatalf("expected per-session cwd in session/new, got:\n%s", newContent)
	}
	closeContent := mustReadFile(t, closeLog)
	if !strings.Contains(closeContent, "sess-1") {
		t.Fatalf("expected StopInstance to send session/close for sess-1, got %q", closeContent)
	}
}

func TestSharedHostIdleTimeoutReapsAndReloads(t *testing.T) {
	pidLog := filepath.Join(t.TempDir(), "pids.log")
	methodsLog := filepath.Join(t.TempDir(), "methods.log")

	exe := writeFakeACPBinary(t, `python3 -c '
import os, sys, json
with open("`+pidLog+`", "a") as f:
    f.write(str(os.getpid()) + "\n")
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    with open("`+methodsLog+`", "a") as f:
        f.write(m + "\n")
    if m == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":1,"authMethods":[],"agentCapabilities":{"loadSession":True}}}), flush=True)
    elif m == "session/new":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"sessionId":"s-idle-1"}}), flush=True)
    elif m == "session/load":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{}}), flush=True)
    elif m == "session/prompt":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)
	adapter := newTestACPAdapter(t, exe, func(o *Options) {
		o.IdleTimeout = 80 * time.Millisecond
	})
	ctx := context.Background()
	defer adapter.Close(ctx)

	inst, _ := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
	sub, _ := adapter.Subscribe(ctx, inst.ID)
	ref, _ := adapter.CreateSession(ctx, inst.ID, agents.CreateSessionOptions{})

	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{Text: "turn 1"}); err != nil {
		t.Fatalf("SendMessage 1: %v", err)
	}
	waitTurnEnd(t, sub)

	// Wait past IdleTimeout and confirm child process was terminated and reaped.
	time.Sleep(200 * time.Millisecond)
	pid1, _ := strconv.Atoi(strings.TrimSpace(mustReadFile(t, pidLog)))
	if err := syscall.Kill(pid1, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("expected idle host pid %d to be reaped, kill(0) = %v", pid1, err)
	}

	// Second turn transparently starts a fresh shared host and uses session/load.
	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{Text: "turn 2"}); err != nil {
		t.Fatalf("SendMessage 2: %v", err)
	}
	waitTurnEnd(t, sub)

	pids := strings.Split(strings.TrimSpace(mustReadFile(t, pidLog)), "\n")
	if len(pids) != 2 {
		t.Fatalf("expected 2 host launches across idle cycle, got %v", pids)
	}
	methods := mustReadFile(t, methodsLog)
	if !strings.Contains(methods, "session/load") {
		t.Fatalf("expected session/load after idle restart, got:\n%s", methods)
	}
}

func TestAdaptiveMCPGatewayInjectionHTTPAndStdioFallback(t *testing.T) {
	// 1. Agent supports HTTP MCP -> direct Http inline injection.
	httpCapture := filepath.Join(t.TempDir(), "http_mcp.json")
	exeHTTP := writeFakeACPBinary(t, `python3 -c '
import sys, json
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if m == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":1,"authMethods":[],"agentCapabilities":{"mcpCapabilities":{"http":True}}}}), flush=True)
    elif m == "session/new":
        with open("`+httpCapture+`", "w") as f:
            json.dump(req.get("params", {}).get("mcpServers", []), f)
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"sessionId":"s-http"}}), flush=True)
    elif m == "session/prompt":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)
	ctx := context.Background()
	aHTTP := newTestACPAdapter(t, exeHTTP, func(o *Options) {
		o.SelfExecutable = "/opt/dev_platform/platform"
		o.ResolveMCPGateway = func(context.Context) (agents.MCPGatewayConfig, bool, error) {
			return agents.MCPGatewayConfig{
				ServerName:  "dev_platform",
				URL:         "http://127.0.0.1:18080/mcp",
				BearerToken: "tok-http-1",
			}, true, nil
		}
	})
	defer aHTTP.Close(ctx)
	if !aHTTP.MCPAutoInjected() {
		t.Fatal("expected MCPAutoInjected() = true")
	}
	inst1, _ := aHTTP.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
	ref1, _ := aHTTP.CreateSession(ctx, inst1.ID, agents.CreateSessionOptions{})
	if err := aHTTP.SendMessage(ctx, *ref1, agents.SendMessageRequest{Text: "hi"}); err != nil {
		t.Fatalf("SendMessage HTTP: %v", err)
	}
	httpRaw := mustReadFile(t, httpCapture)
	if !strings.Contains(httpRaw, `"type":"http"`) && !strings.Contains(httpRaw, `"type": "http"`) {
		t.Fatalf("expected HTTP MCP injection, got %s", httpRaw)
	}
	if !strings.Contains(httpRaw, "Bearer tok-http-1") {
		t.Fatalf("expected Bearer auth header in HTTP MCP injection, got %s", httpRaw)
	}

	// 2. Agent does NOT support HTTP MCP -> automatic stdio HTTP-bridge fallback.
	stdioCapture := filepath.Join(t.TempDir(), "stdio_mcp.json")
	exeStdio := writeFakeACPBinary(t, `python3 -c '
import sys, json
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if m == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":1,"authMethods":[],"agentCapabilities":{"mcpCapabilities":{}}}}), flush=True)
    elif m == "session/new":
        with open("`+stdioCapture+`", "w") as f:
            json.dump(req.get("params", {}).get("mcpServers", []), f)
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"sessionId":"s-stdio"}}), flush=True)
    elif m == "session/prompt":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)
	aStdio := newTestACPAdapter(t, exeStdio, func(o *Options) {
		o.SelfExecutable = "/opt/dev_platform/platform"
		o.ResolveMCPGateway = func(context.Context) (agents.MCPGatewayConfig, bool, error) {
			return agents.MCPGatewayConfig{
				ServerName:  "dev_platform",
				URL:         "http://127.0.0.1:18080/mcp",
				BearerToken: "tok-stdio-1",
			}, true, nil
		}
	})
	defer aStdio.Close(ctx)
	inst2, _ := aStdio.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
	ref2, _ := aStdio.CreateSession(ctx, inst2.ID, agents.CreateSessionOptions{})
	if err := aStdio.SendMessage(ctx, *ref2, agents.SendMessageRequest{Text: "hi"}); err != nil {
		t.Fatalf("SendMessage Stdio: %v", err)
	}
	stdioRaw := mustReadFile(t, stdioCapture)
	if !strings.Contains(stdioRaw, "/opt/dev_platform/platform") || !strings.Contains(stdioRaw, "mcp-stdio") || !strings.Contains(stdioRaw, "PLATFORM_MCP_TOKEN") {
		t.Fatalf("expected stdio bridge command + env token, got %s", stdioRaw)
	}
}

func TestACPModelsWithThoughtLevelVariants(t *testing.T) {
	setLog := filepath.Join(t.TempDir(), "set_cfg.log")
	closeLog := filepath.Join(t.TempDir(), "close.log")
	exe := writeFakeACPBinary(t, `python3 -c '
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
                "agentCapabilities":{
                    "promptCapabilities":{"image":True},
                    "sessionCapabilities":{"close":{}}
                }
            }
        }), flush=True)
    elif m == "session/new":
        count += 1
        print(json.dumps({
            "jsonrpc":"2.0","id":rid,
            "result":{
                "sessionId":"s-mod-" + str(count),
                "configOptions":[
                    {
                        "id":"model","name":"Model","category":"model","type":"select","currentValue":"gemini-4-hydrogen",
                        "options":[{"value":"gemini-4-hydrogen","name":"Gemini 4 Hydrogen"}]
                    },
                    {
                        "id":"thought_level","name":"Thinking Level","category":"thought_level","type":"select","currentValue":"high",
                        "options":[{"value":"low","name":"Low"},{"value":"medium","name":"Medium"},{"value":"high","name":"High"},{"value":"xhigh","name":"Extra"}]
                    }
                ]
            }
        }), flush=True)
    elif m == "session/close":
        with open("`+closeLog+`", "a") as f:
            f.write(p.get("sessionId", "") + "\n")
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{}}), flush=True)
    elif m == "session/set_config_option":
        with open("`+setLog+`", "a") as f:
            f.write(p.get("configId", "") + "=" + p.get("value", "") + "\n")
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"configOptions":[]}}), flush=True)
    elif m == "session/prompt":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)
	ctx := context.Background()
	adapter := newTestACPAdapter(t, exe, func(o *Options) {
		o.EnableACPModels = true
	})
	defer adapter.Close(ctx)

	models, err := adapter.ListModels(ctx, "")
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 1 || models[0].ID != "gemini-4-hydrogen" || !models[0].SupportsImages {
		t.Fatalf("unexpected models: %+v", models)
	}
	if len(models[0].Variants) != 4 || models[0].Variants[2] != "high" {
		t.Fatalf("unexpected variants: %+v", models[0].Variants)
	}
	if !strings.Contains(mustReadFile(t, closeLog), "s-mod-1") {
		t.Fatalf("expected ListModels probe session to close cleanly")
	}

	inst, _ := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
	sub, _ := adapter.Subscribe(ctx, inst.ID)
	ref, _ := adapter.CreateSession(ctx, inst.ID, agents.CreateSessionOptions{Model: "gemini-4-hydrogen#xhigh"})
	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{Text: "hi"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	waitTurnEnd(t, sub)

	setContent := mustReadFile(t, setLog)
	if !strings.Contains(setContent, "model=gemini-4-hydrogen") || !strings.Contains(setContent, "thought_level=xhigh") {
		t.Fatalf("expected both model and thought_level set_config_option, got:\n%s", setContent)
	}
}

func TestPrewarmSessionPromoteAndDiscard(t *testing.T) {
	newCount := 0
	_ = newCount
	promptLog := filepath.Join(t.TempDir(), "prompt.log")
	closeLog := filepath.Join(t.TempDir(), "close.log")
	newLog := filepath.Join(t.TempDir(), "new.log")

	exe := writeFakeACPBinary(t, `python3 -c '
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
            "result":{"protocolVersion":1,"authMethods":[],"agentCapabilities":{"sessionCapabilities":{"close":{}}}}
        }), flush=True)
    elif m == "session/new":
        count += 1
        sid = "prewarm-" + str(count)
        with open("`+newLog+`", "a") as f:
            f.write(sid + "\n")
        print(json.dumps({
            "jsonrpc":"2.0","id":rid,
            "result":{
                "sessionId":sid,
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
        print(json.dumps({
            "jsonrpc":"2.0","method":"session/update",
            "params":{
                "sessionId":sid,
                "update":{
                    "sessionUpdate":"available_commands_update",
                    "availableCommands":[{"name":"plan","description":"Plan mode"},{"name":"compact","description":"Compact"}]
                }
            }
        }), flush=True)
    elif m == "session/close":
        with open("`+closeLog+`", "a") as f:
            f.write(p.get("sessionId", "") + "\n")
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{}}), flush=True)
    elif m == "session/set_config_option":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"configOptions":[]}}), flush=True)
    elif m == "session/prompt":
        with open("`+promptLog+`", "a") as f:
            f.write(p.get("sessionId", "") + "\n")
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"stopReason":"end_turn"}}), flush=True)
'`)
	ctx := context.Background()
	adapter := newTestACPAdapter(t, exe, nil)
	defer adapter.Close(ctx)

	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	sub, _ := adapter.Subscribe(ctx, inst.ID)

	// 1. Prewarm and discard
	draft1, err := adapter.PrewarmSession(ctx, inst.ID, agents.PrewarmSessionOptions{})
	if err != nil {
		t.Fatalf("PrewarmSession 1: %v", err)
	}
	if draft1.DefaultModel != "gemini-4-hydrogen#high" || len(draft1.Models) != 1 || len(draft1.Commands) != 2 {
		t.Fatalf("unexpected prewarm result: %+v", draft1)
	}
	if err := adapter.DiscardPrewarmSession(ctx, inst.ID, draft1.DraftID); err != nil {
		t.Fatalf("DiscardPrewarmSession: %v", err)
	}
	if !strings.Contains(mustReadFile(t, closeLog), "prewarm-1") {
		t.Fatalf("expected discard to send session/close for prewarm-1")
	}

	// 2. Prewarm and promote via CreateSession
	draft2, err := adapter.PrewarmSession(ctx, inst.ID, agents.PrewarmSessionOptions{})
	if err != nil {
		t.Fatalf("PrewarmSession 2: %v", err)
	}
	ref, err := adapter.CreateSession(ctx, inst.ID, agents.CreateSessionOptions{
		Title:   "Promoted",
		Model:   "gemini-4-hydrogen#low",
		DraftID: draft2.DraftID,
	})
	if err != nil {
		t.Fatalf("CreateSession promote: %v", err)
	}
	if ref.SessionID != "prewarm-2" {
		t.Fatalf("promoted SessionID = %q, want prewarm-2", ref.SessionID)
	}
	cmds, err := adapter.ListSessionCommands(ctx, *ref)
	if err != nil || len(cmds) != 2 {
		t.Fatalf("ListSessionCommands = (%+v, %v), want 2 commands", cmds, err)
	}

	if err := adapter.SendMessage(ctx, *ref, agents.SendMessageRequest{Text: "/plan check"}); err != nil {
		t.Fatalf("SendMessage on promoted draft: %v", err)
	}
	waitTurnEnd(t, sub)

	// Only 2 session/new calls total (no third session/new on SendMessage).
	newLines := strings.Split(strings.TrimSpace(mustReadFile(t, newLog)), "\n")
	if len(newLines) != 2 {
		t.Fatalf("expected 2 session/new calls (promoted draft reused), got %v", newLines)
	}
	if strings.TrimSpace(mustReadFile(t, promptLog)) != "prewarm-2" {
		t.Fatalf("expected prompt routed to prewarm-2")
	}
}

func TestListHistoryViaSessionLoadAndOnDemandCommands(t *testing.T) {
	loadCountPath := filepath.Join(t.TempDir(), "loads.txt")
	exe := writeFakeACPBinary(t, fmt.Sprintf(`python3 -c '
import sys, json
load_log = %q
count = 0
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    if m == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{"protocolVersion":1,"authMethods":[],"agentCapabilities":{"loadSession":True,"sessionCapabilities":{"close":{}}}}}), flush=True)
    elif m == "session/load":
        count += 1
        with open(load_log, "a") as f:
            f.write(f"{count}\n")
        sid = req["params"]["sessionId"]
        print(json.dumps({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":sid,"update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"review","description":"Code review"},{"name":"compact","description":"Compact context"}]}}}), flush=True)
        print(json.dumps({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":sid,"update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"历史问题"}}}}), flush=True)
        print(json.dumps({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":sid,"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":f"历史回答#{count}"}}}}), flush=True)
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{}}), flush=True)
    elif m == "session/close":
        print(json.dumps({"jsonrpc":"2.0","id":rid,"result":{}}), flush=True)
'`, loadCountPath))

	adapter := newTestACPAdapter(t, exe, nil)
	ctx := context.Background()
	dir := t.TempDir()
	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{Directory: dir})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}
	defer adapter.StopInstance(ctx, inst.ID)

	ref, err := adapter.ContinueSession(ctx, agents.SessionRef{
		InstanceID: inst.ID,
		Backend:    agents.BackendAgy,
		SessionID:  "hist-1",
	})
	if err != nil {
		t.Fatalf("ContinueSession: %v", err)
	}

	// 1. On-demand slash command listing loads historical session via session/load.
	cmds, err := adapter.ListSessionCommands(ctx, *ref)
	if err != nil {
		t.Fatalf("ListSessionCommands: %v", err)
	}
	if len(cmds) != 2 || cmds[0].Name != "review" {
		t.Fatalf("cmds = %+v, want [review compact]", cmds)
	}

	// 2. First ListHistory consumes the captured replay without a redundant session/load.
	hist1, err := adapter.ListHistory(ctx, agents.ListHistoryRequest{Directory: dir, SessionID: "hist-1"})
	if err != nil {
		t.Fatalf("ListHistory 1: %v", err)
	}
	if len(hist1.Events) != 2 || hist1.Events[0].Message.Text != "历史问题" || hist1.Events[1].Message.Text != "历史回答#1" {
		t.Fatalf("hist1 = %+v", hist1.Events)
	}
	if loads := len(strings.Split(strings.TrimSpace(mustReadFile(t, loadCountPath)), "\n")); loads != 1 {
		t.Fatalf("session/load count after cmds+hist1 = %d, want 1", loads)
	}

	// 3. Subsequent ListHistory triggers a fresh session/load (reload).
	hist2, err := adapter.ListHistory(ctx, agents.ListHistoryRequest{Directory: dir, SessionID: "hist-1"})
	if err != nil {
		t.Fatalf("ListHistory 2: %v", err)
	}
	if len(hist2.Events) != 2 || hist2.Events[1].Message.Text != "历史回答#2" {
		t.Fatalf("hist2 = %+v, want 历史回答#2", hist2.Events)
	}

	// 4. Standalone ListHistory works even after StopInstance.
	if err := adapter.StopInstance(ctx, inst.ID); err != nil {
		t.Fatalf("StopInstance: %v", err)
	}
	hist3, err := adapter.ListHistory(ctx, agents.ListHistoryRequest{Directory: dir, SessionID: "hist-1"})
	if err != nil {
		t.Fatalf("ListHistory standalone: %v", err)
	}
	if len(hist3.Events) != 2 || hist3.Events[1].Message.Text != "历史回答#3" {
		t.Fatalf("hist3 = %+v, want 历史回答#3", hist3.Events)
	}
}

func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func waitTurnEnd(t *testing.T, sub <-chan agents.NormalizedEvent) {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		select {
		case ev := <-sub:
			if ev.Type == agents.EventTurn && ev.Turn != nil && ev.Turn.Phase == agents.TurnEnded {
				return
			}
		case <-timeout:
			t.Fatal("timed out waiting for TurnEnded")
		}
	}
}

