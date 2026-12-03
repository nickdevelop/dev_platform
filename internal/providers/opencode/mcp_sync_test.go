package opencode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"devplatform/internal/core/agents"
)

func TestMCPConfigSyncPreservesExistingEntries(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "opencode", "opencode.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	initial := `{
  "theme": "dark",
  "mcp": {
    "custom": {
      "type": "local",
      "command": ["npx", "custom-mcp"]
    }
  }
}`
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	adapter := New(Options{ConfigFile: cfgPath})
	st, err := adapter.SyncMCPConfig(context.Background(), agents.MCPGatewayConfig{
		ServerName:  "dev_platform",
		URL:         "http://127.0.0.1:18080/mcp",
		BearerToken: "tok-123",
	})
	if err != nil || !st.Configured || !st.Synced {
		t.Fatalf("SyncMCPConfig: st=%+v err=%v", st, err)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["theme"] != "dark" {
		t.Fatalf("expected existing theme key preserved, got %+v", parsed)
	}
	mcpMap := parsed["mcp"].(map[string]any)
	if mcpMap["custom"] == nil || mcpMap["dev_platform"] == nil {
		t.Fatalf("expected both custom and dev_platform MCP entries, got %+v", mcpMap)
	}

	st, err = adapter.RemoveMCPConfig(context.Background(), "dev_platform")
	if err != nil || st.Configured {
		t.Fatalf("RemoveMCPConfig: st=%+v err=%v", st, err)
	}
	raw2, _ := os.ReadFile(cfgPath)
	var parsed2 map[string]any
	_ = json.Unmarshal(raw2, &parsed2)
	mcpMap2 := parsed2["mcp"].(map[string]any)
	if mcpMap2["custom"] == nil || mcpMap2["dev_platform"] != nil {
		t.Fatalf("expected custom preserved and dev_platform removed, got %+v", mcpMap2)
	}
}
