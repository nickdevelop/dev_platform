package pi

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"devplatform/internal/core/agents"
)

func TestMCPConfigSyncPreservesExistingEntries(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), ".pi", "agent", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	initial := `{
  "mcpServers": {
    "filesystem": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "."]
    }
  }
}`
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	adapter := New(Options{MCPConfigFile: cfgPath})
	st, err := adapter.SyncMCPConfig(context.Background(), agents.MCPGatewayConfig{
		ServerName:  "dev_platform",
		URL:         "http://127.0.0.1:18080/mcp",
		BearerToken: "tok-pi",
	})
	if err != nil || !st.Configured || !st.Synced {
		t.Fatalf("SyncMCPConfig: st=%+v err=%v", st, err)
	}

	raw, _ := os.ReadFile(cfgPath)
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	servers := parsed["mcpServers"].(map[string]any)
	if servers["filesystem"] == nil || servers["dev_platform"] == nil {
		t.Fatalf("expected both filesystem and dev_platform, got %+v", servers)
	}

	st, err = adapter.RemoveMCPConfig(context.Background(), "dev_platform")
	if err != nil || st.Configured {
		t.Fatalf("RemoveMCPConfig: st=%+v err=%v", st, err)
	}
}
