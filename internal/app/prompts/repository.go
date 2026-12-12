package prompts

import (
	"errors"
	"strings"

	"gorm.io/gorm"

	"devplatform/internal/app/database"
)

// Repository abstracts prompt persistence.
type Repository interface {
	Create(p Prompt) (Prompt, error)
	Get(id uint) (Prompt, error)
	List(keyword string, promptType string) ([]Prompt, error)
	Update(p Prompt) (Prompt, error)
	IsInUse(id uint) (bool, error)
	Delete(id uint) error
}

// GORMRepository implements Repository over GORM.
type GORMRepository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) *GORMRepository {
	return &GORMRepository{db: db}
}

func toDB(p Prompt) database.Prompt {
	return database.Prompt{
		ID:          p.ID,
		Name:        p.Name,
		Type:        string(NormalizePromptType(p.Type)),
		Description: p.Description,
		Content:     p.Content,
		CreatedAt:   p.CreatedAt,
		UpdatedAt:   p.UpdatedAt,
	}
}

func fromDB(row database.Prompt) Prompt {
	return Prompt{
		ID:          row.ID,
		Name:        row.Name,
		Type:        NormalizePromptType(PromptType(row.Type)),
		Description: row.Description,
		Content:     row.Content,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}
}

func (r *GORMRepository) Create(p Prompt) (Prompt, error) {
	row := toDB(p)
	if err := r.db.Create(&row).Error; err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return Prompt{}, ErrDuplicatePromptName
		}
		return Prompt{}, err
	}
	return fromDB(row), nil
}

func (r *GORMRepository) Get(id uint) (Prompt, error) {
	var row database.Prompt
	if err := r.db.First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Prompt{}, ErrPromptNotFound
		}
		return Prompt{}, err
	}
	return fromDB(row), nil
}

func (r *GORMRepository) List(keyword string, promptType string) ([]Prompt, error) {
	var rows []database.Prompt
	q := r.db.Model(&database.Prompt{})
	if strings.TrimSpace(keyword) != "" {
		pattern := "%" + strings.TrimSpace(keyword) + "%"
		q = q.Where("name LIKE ? OR description LIKE ?", pattern, pattern)
	}
	if strings.TrimSpace(promptType) != "" {
		q = q.Where("type = ?", strings.TrimSpace(promptType))
	}
	if err := q.Order("id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Prompt, 0, len(rows))
	for _, row := range rows {
		out = append(out, fromDB(row))
	}
	return out, nil
}

func (r *GORMRepository) Update(p Prompt) (Prompt, error) {
	row := toDB(p)
	if err := r.db.Save(&row).Error; err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return Prompt{}, ErrDuplicatePromptName
		}
		return Prompt{}, err
	}
	return fromDB(row), nil
}

func (r *GORMRepository) IsInUse(id uint) (bool, error) {
	if r.db.Migrator().HasTable(&database.AgentRole{}) {
		var count int64
		if err := r.db.Model(&database.AgentRole{}).Where("prompt_id = ?", id).Count(&count).Error; err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	if r.db.Migrator().HasTable(&database.ChatGroup{}) {
		var count int64
		if err := r.db.Model(&database.ChatGroup{}).Where("prompt_id = ?", id).Count(&count).Error; err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	if r.db.Migrator().HasTable(&database.Chat{}) {
		var count int64
		if err := r.db.Model(&database.Chat{}).Where("prompt_id = ?", id).Count(&count).Error; err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

func (r *GORMRepository) Delete(id uint) error {
	res := r.db.Delete(&database.Prompt{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrPromptNotFound
	}
	return nil
}
