package agy

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"devplatform/internal/core/agents"
)

var _ agents.MCPConfigSyncer = (*Adapter)(nil)

func (a *Adapter) runMCPCommand(ctx context.Context, args ...string) (string, error) {
	if a.mcpCommandOverride != nil {
		return a.mcpCommandOverride(ctx, args...)
	}
	execCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(execCtx, a.execPath(), args...)
	if len(a.env) > 0 {
		cmd.Env = a.env
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("agy %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// SyncMCPConfig registers or updates the platform's unified MCP server via `agy mcp add`.
func (a *Adapter) SyncMCPConfig(ctx context.Context, cfg agents.MCPGatewayConfig) (agents.MCPSyncStatus, error) {
	args := []string{"mcp", "add", "--type", "http"}
	if strings.TrimSpace(cfg.BearerToken) != "" {
		args = append(args, "--header", "Authorization: Bearer "+cfg.BearerToken)
	}
	args = append(args, cfg.ServerName, cfg.URL)

	if _, err := a.runMCPCommand(ctx, args...); err != nil {
		return agents.MCPSyncStatus{Supported: true, Error: agents.RedactSecrets(err.Error())}, err
	}
	return agents.MCPSyncStatus{
		Supported:  true,
		Configured: true,
		Synced:     true,
		ConfigPath: "agy mcp (" + cfg.ServerName + ")",
		URL:        cfg.URL,
	}, nil
}

// RemoveMCPConfig removes the platform's MCP entry via `agy mcp remove`.
func (a *Adapter) RemoveMCPConfig(ctx context.Context, serverName string) (agents.MCPSyncStatus, error) {
	out, err := a.runMCPCommand(ctx, "mcp", "remove", serverName)
	if err != nil {
		// Treat missing entry as already removed.
		if strings.Contains(strings.ToLower(out+err.Error()), "not found") {
			return agents.MCPSyncStatus{Supported: true}, nil
		}
		return agents.MCPSyncStatus{Supported: true, Error: agents.RedactSecrets(err.Error())}, err
	}
	return agents.MCPSyncStatus{Supported: true}, nil
}

// MCPConfigStatus checks `agy mcp list` to determine whether serverName is configured.
func (a *Adapter) MCPConfigStatus(ctx context.Context, serverName, expectedURL string) (agents.MCPSyncStatus, error) {
	out, err := a.runMCPCommand(ctx, "mcp", "list")
	if err != nil {
		return agents.MCPSyncStatus{Supported: true, Error: agents.RedactSecrets(err.Error())}, err
	}
	st := agents.MCPSyncStatus{
		Supported:  true,
		ConfigPath: "agy mcp",
	}
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, serverName) {
			continue
		}
		st.Configured = true
		trimmedExpected := strings.TrimSpace(expectedURL)
		if trimmedExpected != "" && strings.Contains(line, trimmedExpected) {
			st.URL = trimmedExpected
			st.Synced = true
		} else {
			st.Synced = false
		}
		break
	}
	return st, nil
}
