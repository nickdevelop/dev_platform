package knowledge

import (
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"devplatform/internal/app/database"
)

// Repository persists knowledge base metadata in SQLite.
type Repository interface {
	List() ([]KnowledgeBase, error)
	GetBySlug(slug string) (KnowledgeBase, error)
	EnsureInbox(slug, name, description string) (KnowledgeBase, error)
	Create(base KnowledgeBase) (KnowledgeBase, error)
	Update(slug, name, description string) (KnowledgeBase, error)
	DeleteBySlug(slug string) error
}

type gormRepository struct {
	db *gorm.DB
}

// NewRepository constructs a GORM-backed Repository for knowledge bases.
func NewRepository(db *gorm.DB) Repository {
	return &gormRepository{db: db}
}

func baseFromModel(row database.KnowledgeBase) KnowledgeBase {
	return KnowledgeBase{
		ID:          row.ID,
		Slug:        row.Slug,
		Name:        row.Name,
		Description: row.Description,
		IsInbox:     row.IsInbox,
		SortOrder:   row.SortOrder,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}
}

func (r *gormRepository) List() ([]KnowledgeBase, error) {
	var rows []database.KnowledgeBase
	if err := r.db.Order("is_inbox DESC, sort_order ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("knowledge: list bases: %w", err)
	}
	out := make([]KnowledgeBase, 0, len(rows))
	for _, row := range rows {
		out = append(out, baseFromModel(row))
	}
	return out, nil
}

func (r *gormRepository) GetBySlug(slug string) (KnowledgeBase, error) {
	var row database.KnowledgeBase
	if err := r.db.Where("slug = ?", slug).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return KnowledgeBase{}, ErrBaseNotFound
		}
		return KnowledgeBase{}, fmt.Errorf("knowledge: get base %q: %w", slug, err)
	}
	return baseFromModel(row), nil
}

func (r *gormRepository) EnsureInbox(slug, name, description string) (KnowledgeBase, error) {
	var out database.KnowledgeBase
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var row database.KnowledgeBase
		err := tx.Where("slug = ?", slug).First(&row).Error
		if err == nil {
			changed := false
			if !row.IsInbox {
				row.IsInbox = true
				changed = true
			}
			if row.SortOrder != -1000 {
				row.SortOrder = -1000
				changed = true
			}
			if strings.TrimSpace(row.Name) == "" {
				row.Name = name
				changed = true
			}
			if strings.TrimSpace(row.Description) == "" {
				row.Description = description
				changed = true
			}
			if changed {
				if err := tx.Save(&row).Error; err != nil {
					return err
				}
			}
			out = row
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		row = database.KnowledgeBase{
			Slug:        slug,
			Name:        name,
			Description: description,
			IsInbox:     true,
			SortOrder:   -1000,
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		out = row
		return nil
	})
	if err != nil {
		return KnowledgeBase{}, fmt.Errorf("knowledge: ensure inbox: %w", err)
	}
	return baseFromModel(out), nil
}

func (r *gormRepository) Create(base KnowledgeBase) (KnowledgeBase, error) {
	row := database.KnowledgeBase{
		Slug:        base.Slug,
		Name:        base.Name,
		Description: base.Description,
		IsInbox:     base.IsInbox,
		SortOrder:   base.SortOrder,
	}
	if err := r.db.Transaction(func(tx *gorm.DB) error { return tx.Create(&row).Error }); err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) || strings.Contains(strings.ToLower(err.Error()), "unique") {
			return KnowledgeBase{}, ErrBaseExists
		}
		return KnowledgeBase{}, fmt.Errorf("knowledge: create base %q: %w", base.Slug, err)
	}
	return baseFromModel(row), nil
}

func (r *gormRepository) Update(slug, name, description string) (KnowledgeBase, error) {
	var out database.KnowledgeBase
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var row database.KnowledgeBase
		if err := tx.Where("slug = ?", slug).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrBaseNotFound
			}
			return err
		}
		row.Name = name
		row.Description = description
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
		out = row
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrBaseNotFound) {
			return KnowledgeBase{}, ErrBaseNotFound
		}
		return KnowledgeBase{}, fmt.Errorf("knowledge: update base %q: %w", slug, err)
	}
	return baseFromModel(out), nil
}

func (r *gormRepository) DeleteBySlug(slug string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var row database.KnowledgeBase
		if err := tx.Where("slug = ?", slug).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrBaseNotFound
			}
			return fmt.Errorf("knowledge: load base %q: %w", slug, err)
		}
		if row.IsInbox || row.Slug == InboxSlug {
			return ErrInboxProtected
		}
		if err := tx.Delete(&row).Error; err != nil {
			return fmt.Errorf("knowledge: delete base %q: %w", slug, err)
		}
		return nil
	})
}
