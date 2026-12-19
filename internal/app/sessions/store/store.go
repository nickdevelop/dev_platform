// Package store persists the platform's session index: the durable mapping from
// a platform session id to the (project, backend, instance, agent-native
// session id) it belongs to. It holds no agent logic and no conversation
// transcript; the platform never persists agent-native history.
package store

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"devplatform/internal/app/database"
)

// ErrNotFound reports an operation on a session that is not indexed for the
// authorized project. Unknown ids and sessions owned by another project are
// indistinguishable on purpose, so the API never confirms the existence of a
// session outside the caller's project.
var ErrNotFound = errors.New("sessions: session not found")

// Store is the GORM-backed store for the session index. Every write runs in its
// own transaction so a partial update is never visible.
type Store struct {
	db *gorm.DB
}

// New builds the session index store over the platform database.
func New(db *gorm.DB) *Store {
	return &Store{db: db}
}

// Create inserts one index row.
func (r *Store) Create(row database.AgentSession) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&row).Error
	})
}

// GetByID loads the index row with the given platform id.
func (r *Store) GetByID(id string) (database.AgentSession, error) {
	var row database.AgentSession
	if err := r.db.First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return database.AgentSession{}, fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		return database.AgentSession{}, fmt.Errorf("sessions: load %s: %w", id, err)
	}
	return row, nil
}

// GetByNative loads the index row mapping one native session in a project.
func (r *Store) GetByNative(projectID uint, backend, nativeID string) (database.AgentSession, error) {
	var row database.AgentSession
	if err := r.db.Where("project_id = ? AND backend = ? AND native_session_id = ?", projectID, backend, nativeID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return database.AgentSession{}, fmt.Errorf("%w: %d/%s/%s", ErrNotFound, projectID, backend, nativeID)
		}
		return database.AgentSession{}, fmt.Errorf("sessions: load native %d/%s/%s: %w", projectID, backend, nativeID, err)
	}
	return row, nil
}

// List returns a project's indexed sessions, ordered by updated_at DESC, created_at DESC, id DESC.
func (r *Store) List(projectID uint) ([]database.AgentSession, error) {
	var rows []database.AgentSession
	if err := r.db.Where("project_id = ?", projectID).Order("updated_at DESC, created_at DESC, id DESC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("sessions: list project %d: %w", projectID, err)
	}
	return rows, nil
}

// ListFilter specifies optional server-side filters for ListPagedFiltered.
type ListFilter struct {
	Query         string
	Kind          string
	ExcludeSource string
}

// ListPaged returns a page of a project's sessions, ordered by updated_at DESC, created_at DESC, id DESC.
// If limit <= 0, it returns all sessions.
// It returns (rows, total, error).
func (r *Store) ListPaged(projectID uint, limit, offset int) ([]database.AgentSession, int, error) {
	return r.ListPagedFiltered(projectID, limit, offset, ListFilter{})
}

// ListPagedFiltered returns a filtered page of a project's sessions, ordered by updated_at DESC, created_at DESC, id DESC.
func (r *Store) ListPagedFiltered(projectID uint, limit, offset int, filter ListFilter) ([]database.AgentSession, int, error) {
	base := r.db.Model(&database.AgentSession{}).Where("project_id = ?", projectID)
	if kind := strings.TrimSpace(filter.Kind); kind != "" {
		base = base.Where("kind = ?", kind)
	}
	if excl := strings.TrimSpace(filter.ExcludeSource); excl != "" {
		base = base.Where("(source IS NULL OR source != ?)", excl)
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(q))
		pattern := "%" + escaped + "%"
		base = base.Where(`(LOWER(title) LIKE ? ESCAPE '\' OR LOWER(id) LIKE ? ESCAPE '\')`, pattern, pattern)
	}

	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("sessions: count project %d: %w", projectID, err)
	}
	query := base.Order("updated_at DESC, created_at DESC, id DESC")
	if limit > 0 {
		query = query.Limit(limit).Offset(offset)
	}
	var rows []database.AgentSession
	if err := query.Find(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("sessions: list paged project %d: %w", projectID, err)
	}
	return rows, int(total), nil
}

// ListByInstance returns every indexed session of one instance.
func (r *Store) ListByInstance(instanceID string) ([]database.AgentSession, error) {
	var rows []database.AgentSession
	if err := r.db.Where("instance_id = ?", instanceID).Order("created_at ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("sessions: list instance %s: %w", instanceID, err)
	}
	return rows, nil
}

// Update persists the full row.
func (r *Store) Update(row database.AgentSession) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return tx.Save(&row).Error
	})
}

// UpdateOnContinue persists what one Continue operation may have changed —
// the status, the title the adapter reported, and the instance the session was
// rebound to — while pinning updated_at to the value the row was loaded with.
// The workbench sorts its session list by updated_at as the last-interaction
// time, and opening a session is not an interaction. GORM refreshes that column
// on every Save and on any map update that omits it, so the map must carry the
// loaded value explicitly.
func (r *Store) UpdateOnContinue(row database.AgentSession) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return tx.Model(&database.AgentSession{}).Where("id = ?", row.ID).
			Updates(map[string]any{
				"status":      row.Status,
				"title":       row.Title,
				"instance_id": row.InstanceID,
				"updated_at":  row.UpdatedAt,
			}).Error
	})
}

// UpdateStatus updates only the status column of one row, preserving its updated_at timestamp.
func (r *Store) UpdateStatus(id, status string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return tx.Model(&database.AgentSession{}).Where("id = ?", id).
			UpdateColumn("status", status).Error
	})
}

// UpdateInstanceID updates only the instance_id column of one row, preserving its updated_at timestamp.
func (r *Store) UpdateInstanceID(id, instanceID string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return tx.Model(&database.AgentSession{}).Where("id = ?", id).
			UpdateColumn("instance_id", instanceID).Error
	})
}

// UpdateNativeSessionID binds a pending session row to the native id its backend assigned.
func (r *Store) UpdateNativeSessionID(id, nativeSessionID string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return tx.Model(&database.AgentSession{}).Where("id = ?", id).
			UpdateColumn("native_session_id", nativeSessionID).Error
	})
}

// UpdateModel updates only the model column of one row, preserving its updated_at timestamp.
func (r *Store) UpdateModel(id, model string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return tx.Model(&database.AgentSession{}).Where("id = ?", id).
			UpdateColumn("model", model).Error
	})
}

// TouchUpdatedAt updates only the updated_at column of one row.
func (r *Store) TouchUpdatedAt(id string, at time.Time) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return tx.Model(&database.AgentSession{}).Where("id = ?", id).
			UpdateColumn("updated_at", at).Error
	})
}

// TouchCollabByNative updates updated_at and optional title/status for a collaborative session row.
func (r *Store) TouchCollabByNative(nativeSessionID, title, status string, at time.Time) error {
	updates := map[string]any{
		"updated_at": at,
	}
	if title != "" {
		updates["title"] = title
	}
	if status != "" {
		updates["status"] = status
	}
	return r.db.Transaction(func(tx *gorm.DB) error {
		return tx.Model(&database.AgentSession{}).
			Where("kind = ? AND native_session_id = ?", "collab", nativeSessionID).
			Updates(updates).Error
	})
}

// Delete removes one index row by id along with its persisted transcript
// messages. Re-binding a session onto a new instance uses it to merge away the
// duplicate row discovery may have created for the same native session under
// that instance.
func (r *Store) Delete(id string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("session_id = ?", id).Delete(&database.AgentSessionMessage{}).Error; err != nil {
			return err
		}
		return tx.Delete(&database.AgentSession{}, "id = ?", id).Error
	})
}

// DeleteBackendNatives removes every index row of one backend's given native
// sessions regardless of which project or instance indexed them. The backend
// arrives as a parameter so this method stays free of backend ids; transcript
// data management uses it to purge rows pointing at conversations whose
// transcript was already removed.
func (r *Store) DeleteBackendNatives(backend string, nativeIDs []string) ([]string, error) {
	if backend == "" || len(nativeIDs) == 0 {
		return nil, nil
	}
	var ids []string
	err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&database.AgentSession{}).
			Where("backend = ? AND native_session_id IN ?", backend, nativeIDs).
			Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) > 0 {
			if err := tx.Where("session_id IN ?", ids).Delete(&database.AgentSessionMessage{}).Error; err != nil {
				return err
			}
		}
		return tx.Where("backend = ? AND native_session_id IN ?", backend, nativeIDs).
			Delete(&database.AgentSession{}).Error
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// CountMessages reports how many persisted transcript messages exist for a
// platform session id.
func (r *Store) CountMessages(sessionID string) (int64, error) {
	if sessionID == "" {
		return 0, nil
	}
	var count int64
	if err := r.db.Model(&database.AgentSessionMessage{}).
		Where("session_id = ?", sessionID).
		Count(&count).Error; err != nil {
		return 0, fmt.Errorf("sessions: count messages %s: %w", sessionID, err)
	}
	return count, nil
}

// ListMessages returns all persisted transcript messages for a platform session
// ordered strictly by seq ASC.
func (r *Store) ListMessages(sessionID string) ([]database.AgentSessionMessage, error) {
	if sessionID == "" {
		return nil, nil
	}
	var rows []database.AgentSessionMessage
	if err := r.db.Where("session_id = ?", sessionID).
		Order("seq ASC, id ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("sessions: list messages %s: %w", sessionID, err)
	}
	return rows, nil
}

// AppendMessages appends settled transcript events to a session's persisted
// history atomically, assigning monotonically increasing seq values inside a
// transaction.
func (r *Store) AppendMessages(sessionID string, rows []database.AgentSessionMessage) error {
	if sessionID == "" || len(rows) == 0 {
		return nil
	}
	return r.db.Transaction(func(tx *gorm.DB) error {
		var maxSeq int
		if err := tx.Model(&database.AgentSessionMessage{}).
			Where("session_id = ?", sessionID).
			Select("COALESCE(MAX(seq), 0)").
			Scan(&maxSeq).Error; err != nil {
			return fmt.Errorf("sessions: max message seq %s: %w", sessionID, err)
		}
		batch := make([]database.AgentSessionMessage, len(rows))
		for i, row := range rows {
			row.ID = 0
			row.SessionID = sessionID
			row.Seq = maxSeq + 1 + i
			batch[i] = row
		}
		if err := tx.CreateInBatches(&batch, 100).Error; err != nil {
			return fmt.Errorf("sessions: append messages %s: %w", sessionID, err)
		}
		return nil
	})
}

// ReplaceMessages atomically replaces all persisted transcript messages for a
// session with the provided chronological slice.
func (r *Store) ReplaceMessages(sessionID string, rows []database.AgentSessionMessage) error {
	if sessionID == "" {
		return nil
	}
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("session_id = ?", sessionID).
			Delete(&database.AgentSessionMessage{}).Error; err != nil {
			return fmt.Errorf("sessions: clear messages %s: %w", sessionID, err)
		}
		if len(rows) == 0 {
			return nil
		}
		batch := make([]database.AgentSessionMessage, len(rows))
		for i, row := range rows {
			row.ID = 0
			row.SessionID = sessionID
			row.Seq = i + 1
			batch[i] = row
		}
		if err := tx.CreateInBatches(&batch, 100).Error; err != nil {
			return fmt.Errorf("sessions: replace messages %s: %w", sessionID, err)
		}
		return nil
	})
}

// DeleteMessages removes all persisted transcript messages of one session.
func (r *Store) DeleteMessages(sessionID string) error {
	if sessionID == "" {
		return nil
	}
	return r.db.Transaction(func(tx *gorm.DB) error {
		return tx.Where("session_id = ?", sessionID).
			Delete(&database.AgentSessionMessage{}).Error
	})
}

// RecentSessionRow joins an AgentSession row with its owning project's display name.
type RecentSessionRow struct {
	database.AgentSession
	ProjectName string `gorm:"column:project_name"`
}

// ListRecent returns recent indexed sessions across all non-system projects,
// prioritizing active rows so running/blocked sessions are not truncated before
// in-memory reconciliation and re-ranking.
func (r *Store) ListRecent(limit int, excludeIDs []string) ([]RecentSessionRow, error) {
	query := r.db.Table("agent_sessions").
		Select("agent_sessions.*, projects.name AS project_name").
		Joins("JOIN projects ON projects.id = agent_sessions.project_id").
		Where("(projects.system_key IS NULL OR projects.system_key = '')")
	if len(excludeIDs) > 0 && len(excludeIDs) <= 500 {
		query = query.Where("agent_sessions.id NOT IN ?", excludeIDs)
	}
	query = query.Order("CASE WHEN agent_sessions.status = 'active' THEN 0 ELSE 1 END, agent_sessions.updated_at DESC, agent_sessions.created_at DESC, agent_sessions.id DESC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	var rows []RecentSessionRow
	if err := query.Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("sessions: list recent: %w", err)
	}
	return rows, nil
}
