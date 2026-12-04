package agy

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"devplatform/internal/core/agents"
)

func TestMCPConfigSyncCommands(t *testing.T) {
	var recorded [][]string
	adapter := New(Options{
		MCPCommandOverride: func(ctx context.Context, args ...string) (string, error) {
			recorded = append(recorded, args)
			if len(args) >= 2 && args[1] == "list" {
				return "dev_platform: http://127.0.0.1:18080/mcp (enabled)\n", nil
			}
			return "ok\n", nil
		},
	})

	st, err := adapter.SyncMCPConfig(context.Background(), agents.MCPGatewayConfig{
		ServerName:  "dev_platform",
		URL:         "http://127.0.0.1:18080/mcp",
		BearerToken: "tok-agy",
	})
	if err != nil || !st.Configured || !st.Synced {
		t.Fatalf("SyncMCPConfig: st=%+v err=%v", st, err)
	}
	wantAdd := []string{"mcp", "add", "--type", "http", "--header", "Authorization: Bearer tok-agy", "dev_platform", "http://127.0.0.1:18080/mcp"}
	if !reflect.DeepEqual(recorded[0], wantAdd) {
		t.Fatalf("add args = %v, want %v", recorded[0], wantAdd)
	}

	status, err := adapter.MCPConfigStatus(context.Background(), "dev_platform", "http://127.0.0.1:18080/mcp")
	if err != nil || !status.Configured || !status.Synced {
		t.Fatalf("MCPConfigStatus: %+v err=%v", status, err)
	}

	mismatch, err := adapter.MCPConfigStatus(context.Background(), "dev_platform", "http://127.0.0.1:19999/mcp")
	if err != nil {
		t.Fatalf("MCPConfigStatus (mismatch): err=%v", err)
	}
	if !mismatch.Configured || mismatch.Synced {
		t.Fatalf("expected Configured=true Synced=false on URL mismatch, got %+v", mismatch)
	}

	if _, err := adapter.RemoveMCPConfig(context.Background(), "dev_platform"); err != nil {
		t.Fatalf("RemoveMCPConfig: %v", err)
	}
	last := recorded[len(recorded)-1]
	if !strings.Contains(strings.Join(last, " "), "mcp remove dev_platform") {
		t.Fatalf("unexpected remove command: %v", last)
	}
}
