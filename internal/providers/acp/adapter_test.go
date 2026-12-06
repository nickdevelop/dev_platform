package acp

import (
	"context"
	"encoding/json"
	"errors"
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
	inst := newInstance(agents.BackendAgy, "inst-reap", t.TempDir(), time.Now)
	sess := newACPSession(inst, "", "", PermissionModeConfirm, time.Minute, nil, sessionHooks{})

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := sess.start(ctx, exe, nil, nil); err == nil {
		t.Fatal("start must fail when initialize never answers")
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

