package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ReadJSONObject reads a JSON object file for provider MCP configuration sync.
// If the file does not exist or is empty, it returns an empty object and default 0600 permissions.
func ReadJSONObject(path string) (map[string]any, os.FileMode, error) {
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

// WriteJSONObject atomically writes a JSON object file with pretty formatting and preserved permissions.
func WriteJSONObject(path string, root map[string]any, perm os.FileMode) error {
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
