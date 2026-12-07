package opencode

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"devplatform/internal/core/agents"
)

func writeFakeOpenCodeACP(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake python ACP script requires unix shell")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode")
	content := "#!/usr/bin/env python3\n" + script
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write fake opencode: %v", err)
	}
	return path
}

func TestCapabilities(t *testing.T) {
	adapter := New(Options{})
	caps := adapter.Capabilities()
	if !caps.SessionHistory {
		t.Fatal("expected SessionHistory capability")
	}
	if !caps.ModelSelection {
		t.Fatal("expected ModelSelection capability")
	}
	if !caps.ToolConfirmation {
		t.Fatal("expected ToolConfirmation capability")
	}
	if !caps.SessionPrewarm {
		t.Fatal("expected SessionPrewarm capability")
	}
	if !caps.Streaming {
		t.Fatal("expected Streaming capability")
	}
	if !caps.Interrupt {
		t.Fatal("expected Interrupt capability")
	}
}

func TestOpenCodeACPLaunchesACPSubcommandAndSupportsResumeAndCompact(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "args.txt")
	promptsFile := filepath.Join(t.TempDir(), "prompts.txt")
	exe := writeFakeOpenCodeACP(t, `
import json, sys, os

args_file = `+`"`+argsFile+`"`+`
prompts_file = `+`"`+promptsFile+`"`+`
with open(args_file, "w") as f:
    f.write(" ".join(sys.argv[1:]))

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    req = json.loads(line)
    rid = req.get("id")
    method = req.get("method")
    params = req.get("params") or {}
    if method == "initialize":
        send({
            "jsonrpc": "2.0",
            "id": rid,
            "result": {
                "protocolVersion": 1,
                "agentCapabilities": {
                    "loadSession": True,
                    "mcpCapabilities": {"http": True, "sse": False},
                    "promptCapabilities": {"embeddedContext": True, "image": True},
                },
                "agentInfo": {"name": "OpenCode", "version": "2.4.3"},
            },
        })
    elif method == "session/new":
        send({
            "jsonrpc": "2.0",
            "id": rid,
            "result": {
                "sessionId": "ses_new_123",
                "configOptions": [{
                    "id": "model",
                    "name": "Model",
                    "category": "model",
                    "type": "select",
                    "currentValue": "provider/model-a",
                    "options": [{"value": "provider/model-a", "name": "Model A"}],
                }],
            },
        })
        send({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": "ses_new_123",
                "update": {
                    "sessionUpdate": "available_commands_update",
                    "availableCommands": [{"name": "compact", "description": "Compact session"}],
                },
            },
        })
    elif method == "session/load":
        sid = params.get("sessionId")
        send({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": sid,
                "update": {
                    "sessionUpdate": "user_message_chunk",
                    "content": {"type": "text", "text": "legacy question"},
                },
            },
        })
        send({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": sid,
                "update": {
                    "sessionUpdate": "agent_message_chunk",
                    "content": {"type": "text", "text": "legacy answer"},
                },
            },
        })
        send({
            "jsonrpc": "2.0",
            "id": rid,
            "result": {
                "configOptions": [{
                    "id": "model",
                    "name": "Model",
                    "category": "model",
                    "type": "select",
                    "currentValue": "provider/model-a",
                    "options": [{"value": "provider/model-a", "name": "Model A"}],
                }],
            },
        })
    elif method == "session/prompt":
        sid = params.get("sessionId")
        prompt = params.get("prompt") or []
        text = " ".join(p.get("text", "") for p in prompt if p.get("type") == "text")
        with open(prompts_file, "a") as f:
            f.write(sid + ":" + text + "\n")
        send({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": sid,
                "update": {
                    "sessionUpdate": "agent_message_chunk",
                    "content": {"type": "text", "text": "ok:" + text},
                },
            },
        })
        send({
            "jsonrpc": "2.0",
            "id": rid,
            "result": {"stopReason": "end_turn"},
        })
`)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	workDir := t.TempDir()
	adapter := New(Options{
		Executable: exe,
		WorkDir:    workDir,
		ResolveMCPGateway: func(context.Context) (agents.MCPGatewayConfig, bool, error) {
			return agents.MCPGatewayConfig{
				ServerName:  "dev-platform",
				URL:         "http://127.0.0.1:18080/api/mcp",
				BearerToken: "secret",
			}, true, nil
		},
	})
	defer func() { _ = adapter.Close(context.Background()) }()

	if !adapter.MCPAutoInjected() {
		t.Fatal("expected MCPAutoInjected() == true")
	}

	models, err := adapter.ListModels(ctx, workDir)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 1 || models[0].ID != "provider/model-a" {
		t.Fatalf("models = %+v, want [provider/model-a]", models)
	}

	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	if strings.TrimSpace(string(rawArgs)) != "acp" {
		t.Fatalf("opencode args = %q, want %q", strings.TrimSpace(string(rawArgs)), "acp")
	}

	inst, err := adapter.StartInstance(ctx, agents.StartInstanceRequest{
		Directory: workDir,
	})
	if err != nil {
		t.Fatalf("StartInstance: %v", err)
	}

	events, err := adapter.Subscribe(ctx, inst.ID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	// Verify resuming a legacy opencode session ID via ACP session/load and sending /compact.
	legacyRef := agents.SessionRef{
		Backend:    agents.BackendOpenCodeV2,
		InstanceID: inst.ID,
		SessionID:  "ses_legacy_rest_001",
	}
	resumed, err := adapter.ContinueSession(ctx, legacyRef)
	if err != nil {
		t.Fatalf("ContinueSession(legacy): %v", err)
	}
	if resumed.SessionID != "ses_legacy_rest_001" {
		t.Fatalf("resumed SessionID = %q, want ses_legacy_rest_001", resumed.SessionID)
	}

	if err := adapter.SendMessage(ctx, *resumed, agents.SendMessageRequest{
		Text: "/compact",
	}); err != nil {
		t.Fatalf("SendMessage(/compact): %v", err)
	}

	deadline := time.After(5 * time.Second)
	var sawReply bool
	for !sawReply {
		select {
		case ev := <-events:
			if ev.Type == agents.EventMessage && ev.Message != nil && strings.Contains(ev.Message.Text, "ok:/compact") {
				sawReply = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for assistant reply to /compact")
		}
	}

	history, err := adapter.ListHistory(ctx, agents.ListHistoryRequest{
		Directory: workDir,
		SessionID: "ses_legacy_rest_001",
	})
	if err != nil {
		t.Fatalf("ListHistory(legacy): %v", err)
	}
	if len(history.Events) < 2 {
		t.Fatalf("expected replayed legacy events, got %+v", history.Events)
	}

	cmds, err := adapter.ListSessionCommands(ctx, agents.SessionRef{
		Backend:    agents.BackendOpenCodeV2,
		InstanceID: inst.ID,
		SessionID:  "ses_new_123",
	})
	if err != nil {
		t.Fatalf("ListSessionCommands: %v", err)
	}
	if len(cmds) != 1 || cmds[0].Name != "compact" {
		t.Fatalf("commands = %+v, want [compact]", cmds)
	}
}
