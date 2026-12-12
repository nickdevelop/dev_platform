package agentdata

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"devplatform/internal/app/database"
)

// Repository abstracts transcript session and message persistence for agentdata.
type Repository interface {
	CreateSession(ctx context.Context, sessionID, directory, title string, createdAt time.Time) error
	SetModel(ctx context.Context, sessionID, model string) error
	Append(ctx context.Context, sessionID string, records []Record) error
	Load(ctx context.Context, sessionID string) ([]Record, error)
	Exists(ctx context.Context, sessionID string) (bool, error)
	ListSessions(ctx context.Context, limit, offset int) ([]SessionSummary, int64, error)
	DeleteSession(ctx context.Context, sessionID string) error
	ClearSessions(ctx context.Context, sessionIDs []string) (int64, error)
}

type gormRepository struct {
	db *gorm.DB
}

// NewGORMRepository builds the SQLite-backed transcript repository.
func NewGORMRepository(db *gorm.DB) Repository {
	if db == nil {
		panic("agentdata: nil gorm.DB")
	}
	return &gormRepository{db: db}
}

func (r *gormRepository) CreateSession(ctx context.Context, sessionID, directory, title string, createdAt time.Time) error {
	row := database.BuiltinAgentSession{
		SessionID: sessionID,
		Directory: directory,
		Title:     title,
		CreatedAt: createdAt,
		UpdatedAt: createdAt,
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			// The provider may create the same id again (e.g. a continue on
			// a fresh runtime); an existing row wins.
			if errors.Is(err, gorm.ErrDuplicatedKey) {
				return nil
			}
			return fmt.Errorf("agentdata: create session: %w", err)
		}
		return nil
	})
}

func (r *gormRepository) SetModel(ctx context.Context, sessionID, model string) error {
	return r.db.WithContext(ctx).Model(&database.BuiltinAgentSession{}).
		Where("session_id = ?", sessionID).
		Update("model", model).Error
}

func (r *gormRepository) Append(ctx context.Context, sessionID string, records []Record) error {
	rows := make([]database.BuiltinAgentMessage, 0, len(records))
	for _, record := range records {
		created := record.CreatedAt
		if created.IsZero() {
			created = time.Now().UTC()
		}
		rows = append(rows, database.BuiltinAgentMessage{
			SessionID: sessionID,
			Seq:       record.Seq,
			Kind:      record.Kind,
			Content:   record.Content,
			Payload:   string(record.Payload),
			CreatedAt: created,
		})
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&rows).Error; err != nil {
			return fmt.Errorf("agentdata: append %s: %w", sessionID, err)
		}
		if err := tx.Model(&database.BuiltinAgentSession{}).
			Where("session_id = ?", sessionID).
			Update("updated_at", time.Now().UTC()).Error; err != nil {
			return fmt.Errorf("agentdata: touch session %s: %w", sessionID, err)
		}
		return nil
	})
}

func (r *gormRepository) Load(ctx context.Context, sessionID string) ([]Record, error) {
	rows := make([]database.BuiltinAgentMessage, 0)
	if err := r.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Order("seq ASC, id ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("agentdata: load %s: %w", sessionID, err)
	}
	records := make([]Record, 0, len(rows))
	for _, row := range rows {
		records = append(records, Record{
			Seq:       row.Seq,
			Kind:      row.Kind,
			Content:   row.Content,
			Payload:   []byte(row.Payload),
			CreatedAt: row.CreatedAt,
		})
	}
	return records, nil
}

func (r *gormRepository) Exists(ctx context.Context, sessionID string) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&database.BuiltinAgentSession{}).
		Where("session_id = ?", sessionID).Count(&count).Error; err != nil {
		return false, fmt.Errorf("agentdata: exists %s: %w", sessionID, err)
	}
	return count > 0, nil
}

func (r *gormRepository) ListSessions(ctx context.Context, limit, offset int) ([]SessionSummary, int64, error) {
	var total int64
	if err := r.db.WithContext(ctx).Model(&database.BuiltinAgentSession{}).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("agentdata: count sessions: %w", err)
	}

	query := r.db.WithContext(ctx).Table("agent_builtin_sessions AS s").
		Select(`s.session_id, s.title, s.directory, s.model, s.created_at, s.updated_at,
			(SELECT COUNT(*) FROM agent_builtin_messages AS m WHERE m.session_id = s.session_id) AS message_count`).
		Order("s.updated_at DESC, s.id DESC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	if offset > 0 {
		query = query.Offset(offset)
	}
	var rows []SessionSummary
	if err := query.Scan(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("agentdata: list sessions: %w", err)
	}
	return rows, total, nil
}

func (r *gormRepository) DeleteSession(ctx context.Context, sessionID string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("session_id = ?", sessionID).
			Delete(&database.BuiltinAgentMessage{}).Error; err != nil {
			return fmt.Errorf("agentdata: delete messages %s: %w", sessionID, err)
		}
		if err := tx.Where("session_id = ?", sessionID).
			Delete(&database.BuiltinAgentSession{}).Error; err != nil {
			return fmt.Errorf("agentdata: delete session %s: %w", sessionID, err)
		}
		return nil
	})
}

func (r *gormRepository) ClearSessions(ctx context.Context, sessionIDs []string) (int64, error) {
	var removed int64
	if err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Where("session_id IN ?", sessionIDs).Delete(&database.BuiltinAgentSession{})
		if result.Error != nil {
			return fmt.Errorf("agentdata: clear sessions: %w", result.Error)
		}
		removed = result.RowsAffected
		if err := tx.Where("session_id IN ?", sessionIDs).Delete(&database.BuiltinAgentMessage{}).Error; err != nil {
			return fmt.Errorf("agentdata: clear messages: %w", err)
		}
		return nil
	}); err != nil {
		return 0, err
	}
	return removed, nil
}
