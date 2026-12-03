package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"devplatform/internal/app/database"
)

const gatewayConfigKey = "platform:mcp:config"

// Repository persists external MCP servers and gateway settings.
type Repository struct {
	db      *gorm.DB
	secrets SecretStore
}

// NewRepository creates a GORM-backed MCP repository.
func NewRepository(db *gorm.DB, secrets SecretStore) *Repository {
	return &Repository{db: db, secrets: secrets}
}

func (r *Repository) GetGatewaySettings() (GatewaySettings, error) {
	cfg := GatewaySettings{
		Enabled:        true,
		AutoSyncAgents: false,
	}
	if r.db == nil {
		return cfg, nil
	}
	var row database.Setting
	res := r.db.Where("key = ?", gatewayConfigKey).Limit(1).Find(&row)
	if res.Error != nil {
		return cfg, fmt.Errorf("mcp: load gateway settings: %w", res.Error)
	}
	if res.RowsAffected == 0 || strings.TrimSpace(row.Value) == "" {
		return cfg, nil
	}
	var stored struct {
		Enabled        bool   `json:"enabled"`
		AutoSyncAgents bool   `json:"autoSyncAgents"`
		TokenSecretRef string `json:"tokenSecretRef"`
		UpdatedAt      string `json:"updatedAt,omitempty"`
	}
	if err := json.Unmarshal([]byte(row.Value), &stored); err != nil {
		return cfg, nil
	}
	return GatewaySettings{
		Enabled:        stored.Enabled,
		AutoSyncAgents: stored.AutoSyncAgents,
		TokenSecretRef: stored.TokenSecretRef,
		UpdatedAt:      stored.UpdatedAt,
	}, nil
}

func (r *Repository) SaveGatewaySettings(cfg GatewaySettings) (GatewaySettings, error) {
	cfg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.Marshal(struct {
		Enabled        bool   `json:"enabled"`
		AutoSyncAgents bool   `json:"autoSyncAgents"`
		TokenSecretRef string `json:"tokenSecretRef"`
		UpdatedAt      string `json:"updatedAt,omitempty"`
	}{
		Enabled:        cfg.Enabled,
		AutoSyncAgents: cfg.AutoSyncAgents,
		TokenSecretRef: cfg.TokenSecretRef,
		UpdatedAt:      cfg.UpdatedAt,
	})
	if err != nil {
		return GatewaySettings{}, fmt.Errorf("mcp: encode gateway settings: %w", err)
	}
	row := database.Setting{Key: gatewayConfigKey, Value: string(raw)}
	if err := r.db.Save(&row).Error; err != nil {
		return GatewaySettings{}, fmt.Errorf("mcp: save gateway settings: %w", err)
	}
	return cfg, nil
}

func (r *Repository) ListServers() ([]database.MCPServer, error) {
	var rows []database.MCPServer
	if err := r.db.Order("id ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("mcp: list servers: %w", err)
	}
	return rows, nil
}

func (r *Repository) GetServer(id uint) (database.MCPServer, error) {
	var row database.MCPServer
	err := r.db.First(&row, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return database.MCPServer{}, ErrServerNotFound
	}
	if err != nil {
		return database.MCPServer{}, fmt.Errorf("mcp: get server %d: %w", id, err)
	}
	return row, nil
}

func (r *Repository) GetServerBySlug(slug string) (database.MCPServer, bool, error) {
	var row database.MCPServer
	res := r.db.Where("slug = ?", slug).Limit(1).Find(&row)
	if res.Error != nil {
		return database.MCPServer{}, false, res.Error
	}
	if res.RowsAffected == 0 {
		return database.MCPServer{}, false, nil
	}
	return row, true, nil
}

func (r *Repository) CreateServer(row *database.MCPServer) error {
	if err := r.db.Create(row).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return ErrServerConflict
		}
		return fmt.Errorf("mcp: create server: %w", err)
	}
	return nil
}

func (r *Repository) UpdateServer(row *database.MCPServer) error {
	if err := r.db.Save(row).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return ErrServerConflict
		}
		return fmt.Errorf("mcp: update server %d: %w", row.ID, err)
	}
	return nil
}

func (r *Repository) DeleteServer(id uint) error {
	res := r.db.Delete(&database.MCPServer{}, id)
	if res.Error != nil {
		return fmt.Errorf("mcp: delete server %d: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrServerNotFound
	}
	return nil
}

func (r *Repository) saveSecretMap(ctx context.Context, ref string, values map[string]string) (string, error) {
	if r.secrets == nil {
		return ref, nil
	}
	if len(values) == 0 {
		if ref != "" {
			_ = r.secrets.Delete(ctx, ref)
		}
		return "", nil
	}
	if ref == "" {
		ref = fmt.Sprintf("mcp_map_%d", time.Now().UnixNano())
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return "", err
	}
	if err := r.secrets.Set(ctx, ref, string(raw)); err != nil {
		return "", err
	}
	return ref, nil
}

func (r *Repository) loadSecretMap(ctx context.Context, ref string) map[string]string {
	if r.secrets == nil || strings.TrimSpace(ref) == "" {
		return nil
	}
	raw, err := r.secrets.Get(ctx, ref)
	if err != nil || strings.TrimSpace(raw) == "" {
		return nil
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

func (r *Repository) deleteSecret(ctx context.Context, ref string) {
	if r.secrets != nil && strings.TrimSpace(ref) != "" {
		_ = r.secrets.Delete(ctx, ref)
	}
}

func (r *Repository) ListAllToolConfigs() ([]database.MCPToolConfig, error) {
	if r.db == nil {
		return nil, nil
	}
	var rows []database.MCPToolConfig
	if err := r.db.Order("server_slug ASC, raw_name ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("mcp: list tool configs: %w", err)
	}
	return rows, nil
}

func (r *Repository) ListToolConfigsByServer(serverSlug string) ([]database.MCPToolConfig, error) {
	if r.db == nil {
		return nil, nil
	}
	var rows []database.MCPToolConfig
	if err := r.db.Where("server_slug = ?", serverSlug).Order("raw_name ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("mcp: list tool configs for %q: %w", serverSlug, err)
	}
	return rows, nil
}

func (r *Repository) GetToolConfig(serverSlug, rawName string) (database.MCPToolConfig, bool, error) {
	if r.db == nil {
		return database.MCPToolConfig{}, false, nil
	}
	var row database.MCPToolConfig
	res := r.db.Where("server_slug = ? AND raw_name = ?", serverSlug, rawName).Limit(1).Find(&row)
	if res.Error != nil {
		return database.MCPToolConfig{}, false, fmt.Errorf("mcp: get tool config %q/%q: %w", serverSlug, rawName, res.Error)
	}
	if res.RowsAffected == 0 {
		return database.MCPToolConfig{}, false, nil
	}
	return row, true, nil
}

func (r *Repository) UpsertToolConfig(row *database.MCPToolConfig) error {
	if r.db == nil {
		return nil
	}
	if row.ID == 0 {
		if err := r.db.Create(row).Error; err != nil {
			return fmt.Errorf("mcp: create tool config: %w", err)
		}
		return nil
	}
	if err := r.db.Save(row).Error; err != nil {
		return fmt.Errorf("mcp: save tool config: %w", err)
	}
	return nil
}

func (r *Repository) RenameToolConfigServerSlug(oldSlug, newSlug string) error {
	if r.db == nil || oldSlug == "" || newSlug == "" || oldSlug == newSlug {
		return nil
	}
	if err := r.db.Model(&database.MCPToolConfig{}).
		Where("server_slug = ?", oldSlug).
		Update("server_slug", newSlug).Error; err != nil {
		return fmt.Errorf("mcp: rename tool config server_slug %q -> %q: %w", oldSlug, newSlug, err)
	}
	return nil
}

func (r *Repository) DeleteToolConfigsByServer(serverSlug string) error {
	if r.db == nil || serverSlug == "" {
		return nil
	}
	if err := r.db.Where("server_slug = ?", serverSlug).Delete(&database.MCPToolConfig{}).Error; err != nil {
		return fmt.Errorf("mcp: delete tool configs for %q: %w", serverSlug, err)
	}
	return nil
}
