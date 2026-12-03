package pi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"devplatform/internal/core/agents"
)

var _ agents.MCPConfigSyncer = (*Adapter)(nil)

func (a *Adapter) mcpConfigPath() (string, error) {
	if strings.TrimSpace(a.mcpConfigFile) != "" {
		return a.mcpConfigFile, nil
	}
	if dir := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); dir != "" {
		return filepath.Join(dir, "mcp.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("pi: resolve home directory: %w", err)
	}
	return filepath.Join(home, ".pi", "agent", "mcp.json"), nil
}

// SyncMCPConfig merges the platform's unified MCP endpoint into ~/.pi/agent/mcp.json
// without overwriting user-configured mcpServers entries.
func (a *Adapter) SyncMCPConfig(ctx context.Context, cfg agents.MCPGatewayConfig) (agents.MCPSyncStatus, error) {
	path, err := a.mcpConfigPath()
	if err != nil {
		return agents.MCPSyncStatus{Supported: true, Error: err.Error()}, err
	}
	root, perm, err := readJSONObject(path)
	if err != nil {
		return agents.MCPSyncStatus{Supported: true, ConfigPath: path, Error: err.Error()}, err
	}

	servers, ok := root["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		servers = make(map[string]any)
	}
	entry := map[string]any{
		"type":        "streamable-http",
		"url":         cfg.URL,
		"description": "dev_platform unified memory and MCP tools gateway",
	}
	if strings.TrimSpace(cfg.BearerToken) != "" {
		entry["headers"] = map[string]any{
			"Authorization": "Bearer " + cfg.BearerToken,
		}
	}
	servers[cfg.ServerName] = entry
	root["mcpServers"] = servers

	if err := writeJSONObject(path, root, perm); err != nil {
		return agents.MCPSyncStatus{Supported: true, ConfigPath: path, Error: err.Error()}, err
	}
	return agents.MCPSyncStatus{
		Supported:  true,
		Configured: true,
		Synced:     true,
		ConfigPath: path,
		URL:        cfg.URL,
	}, nil
}

// RemoveMCPConfig removes the platform entry from pi's mcp.json.
func (a *Adapter) RemoveMCPConfig(ctx context.Context, serverName string) (agents.MCPSyncStatus, error) {
	path, err := a.mcpConfigPath()
	if err != nil {
		return agents.MCPSyncStatus{Supported: true, Error: err.Error()}, err
	}
	if _, statErr := os.Stat(path); errors.Is(statErr, os.ErrNotExist) {
		return agents.MCPSyncStatus{Supported: true, ConfigPath: path}, nil
	}
	root, perm, err := readJSONObject(path)
	if err != nil {
		return agents.MCPSyncStatus{Supported: true, ConfigPath: path, Error: err.Error()}, err
	}
	if servers, ok := root["mcpServers"].(map[string]any); ok && servers != nil {
		delete(servers, serverName)
		root["mcpServers"] = servers
		if err := writeJSONObject(path, root, perm); err != nil {
			return agents.MCPSyncStatus{Supported: true, ConfigPath: path, Error: err.Error()}, err
		}
	}
	return agents.MCPSyncStatus{Supported: true, ConfigPath: path}, nil
}

// MCPConfigStatus checks whether the platform MCP server is configured in mcp.json.
func (a *Adapter) MCPConfigStatus(ctx context.Context, serverName, expectedURL string) (agents.MCPSyncStatus, error) {
	path, err := a.mcpConfigPath()
	if err != nil {
		return agents.MCPSyncStatus{Supported: true, Error: err.Error()}, err
	}
	st := agents.MCPSyncStatus{Supported: true, ConfigPath: path}
	if _, statErr := os.Stat(path); errors.Is(statErr, os.ErrNotExist) {
		return st, nil
	}
	root, _, err := readJSONObject(path)
	if err != nil {
		st.Error = err.Error()
		return st, err
	}
	servers, _ := root["mcpServers"].(map[string]any)
	entry, _ := servers[serverName].(map[string]any)
	if entry == nil {
		return st, nil
	}
	urlVal, _ := entry["url"].(string)
	st.Configured = true
	st.URL = urlVal
	st.Synced = expectedURL != "" && strings.TrimSpace(urlVal) == strings.TrimSpace(expectedURL)
	return st, nil
}

func readJSONObject(path string) (map[string]any, os.FileMode, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, 0o600, nil
	}
	if err != nil {
		return nil, 0, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return map[string]any{}, info.Mode().Perm(), nil
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, 0, fmt.Errorf("parse %s: %w", path, err)
	}
	if root == nil {
		root = map[string]any{}
	}
	return root, info.Mode().Perm(), nil
}

func writeJSONObject(path string, root map[string]any, perm os.FileMode) error {
	if perm == 0 {
		perm = 0o600
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, encoded, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
