package memory

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"devplatform/internal/app/database"
)

const policySettingKey = "platform:memory:config"

// Repository persists memories and memory policy configuration.
type Repository struct {
	db *gorm.DB
}

// NewRepository builds a GORM-backed memory repository.
func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) GetPolicy() (PolicyConfig, error) {
	cfg := DefaultPolicyConfig()
	if r.db == nil {
		return cfg, nil
	}
	var row database.Setting
	res := r.db.Where("key = ?", policySettingKey).Limit(1).Find(&row)
	if res.Error != nil {
		return cfg, fmt.Errorf("memory: load policy: %w", res.Error)
	}
	if res.RowsAffected == 0 || strings.TrimSpace(row.Value) == "" {
		return cfg, nil
	}
	if err := json.Unmarshal([]byte(row.Value), &cfg); err != nil {
		return DefaultPolicyConfig(), nil
	}
	return normalizePolicy(cfg), nil
}

func (r *Repository) SavePolicy(cfg PolicyConfig) (PolicyConfig, error) {
	cfg = normalizePolicy(cfg)
	cfg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.Marshal(cfg)
	if err != nil {
		return PolicyConfig{}, fmt.Errorf("memory: encode policy: %w", err)
	}
	row := database.Setting{Key: policySettingKey, Value: string(raw)}
	if err := r.db.Save(&row).Error; err != nil {
		return PolicyConfig{}, fmt.Errorf("memory: save policy: %w", err)
	}
	return cfg, nil
}

func (r *Repository) List(q ListQuery) ([]database.Memory, int, error) {
	tx := r.db.Model(&database.Memory{})
	switch q.Scope {
	case ScopeGlobal:
		tx = tx.Where("scope = ?", ScopeGlobal)
	case ScopeProject:
		tx = tx.Where("scope = ?", ScopeProject)
		if q.ProjectID > 0 {
			tx = tx.Where("project_id = ?", q.ProjectID)
		}
	default:
		if q.ProjectID > 0 {
			tx = tx.Where("project_id = ?", q.ProjectID)
		}
	}
	if q.Category != "" && q.Category != "all" {
		tx = tx.Where("category = ?", q.Category)
	}
	if kw := strings.TrimSpace(q.Keyword); kw != "" {
		like := "%" + kw + "%"
		tx = tx.Where("(title LIKE ? OR content LIKE ? OR tags LIKE ?)", like, like, like)
	}

	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("memory: count: %w", err)
	}

	limit := q.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}

	var rows []database.Memory
	if err := tx.Order("updated_at DESC, id DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("memory: list: %w", err)
	}
	return rows, int(total), nil
}

func (r *Repository) LoadCandidates(scope string, projectID uint, category string) ([]database.Memory, error) {
	tx := r.db.Model(&database.Memory{})
	switch scope {
	case ScopeGlobal:
		tx = tx.Where("scope = ?", ScopeGlobal)
	case ScopeProject:
		if projectID > 0 {
			tx = tx.Where("scope = ? AND project_id = ?", ScopeProject, projectID)
		} else {
			tx = tx.Where("scope = ?", ScopeProject)
		}
	default: // ScopeAll or empty
		if projectID > 0 {
			tx = tx.Where("(scope = ? OR (scope = ? AND project_id = ?))", ScopeGlobal, ScopeProject, projectID)
		} else {
			tx = tx.Where("scope = ?", ScopeGlobal)
		}
	}
	if category != "" && category != "all" {
		tx = tx.Where("category = ?", category)
	}
	var rows []database.Memory
	if err := tx.Order("importance DESC, updated_at DESC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("memory: load candidates: %w", err)
	}
	return rows, nil
}

func (r *Repository) ListAll() ([]database.Memory, error) {
	var rows []database.Memory
	if err := r.db.Order("id ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("memory: list all: %w", err)
	}
	return rows, nil
}

func (r *Repository) Get(id uint) (database.Memory, error) {
	var row database.Memory
	err := r.db.First(&row, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return database.Memory{}, ErrMemoryNotFound
	}
	if err != nil {
		return database.Memory{}, fmt.Errorf("memory: get %d: %w", id, err)
	}
	return row, nil
}

func (r *Repository) FindByDedupKey(scope string, projectID uint, dedupKey string) (database.Memory, bool, error) {
	if strings.TrimSpace(dedupKey) == "" {
		return database.Memory{}, false, nil
	}
	var row database.Memory
	res := r.db.Where("scope = ? AND project_id = ? AND dedup_key = ?", scope, projectID, dedupKey).Limit(1).Find(&row)
	if res.Error != nil {
		return database.Memory{}, false, res.Error
	}
	if res.RowsAffected == 0 {
		return database.Memory{}, false, nil
	}
	return row, true, nil
}

func (r *Repository) Create(row *database.Memory) error {
	if err := r.db.Create(row).Error; err != nil {
		return fmt.Errorf("memory: create: %w", err)
	}
	return nil
}

func (r *Repository) Update(row *database.Memory) error {
	if err := r.db.Save(row).Error; err != nil {
		return fmt.Errorf("memory: update %d: %w", row.ID, err)
	}
	return nil
}

func (r *Repository) Delete(id uint) error {
	res := r.db.Delete(&database.Memory{}, id)
	if res.Error != nil {
		return fmt.Errorf("memory: delete %d: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrMemoryNotFound
	}
	return nil
}

func (r *Repository) RecordHits(ids []uint, at time.Time) {
	if len(ids) == 0 || r.db == nil {
		return
	}
	_ = r.db.Model(&database.Memory{}).
		Where("id IN ?", ids).
		Updates(map[string]any{
			"hit_count":    gorm.Expr("hit_count + 1"),
			"last_used_at": at,
		}).Error
}
