package database

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// schemaMigration records one applied migration version; it is the
// bookkeeping table for the versioned migration steps below.
type schemaMigration struct {
	Version   int64     `gorm:"primaryKey;column:version;not null"`
	Name      string    `gorm:"column:name;not null"`
	AppliedAt time.Time `gorm:"column:applied_at"`
}

// TableName pins the bookkeeping table name.
func (schemaMigration) TableName() string { return "schema_migrations" }

// migrationStep is one explicit, versioned schema change.
type migrationStep struct {
	version int64
	name    string
	run     func(tx *gorm.DB) error
}

// Legacy migration models: these tables were created by early migrations and
// subsequently dropped. They are kept private to migrations.go so the migration
// history remains self-contained without polluting the active domain models.
type legacyWorkspaceRoot struct {
	ID        uint   `gorm:"primaryKey;column:id"`
	Path      string `gorm:"column:path;not null;uniqueIndex"`
	CreatedAt time.Time
}

func (legacyWorkspaceRoot) TableName() string { return "workspace_roots" }

type legacyAgentBackendConfig struct {
	ID        uint   `gorm:"primaryKey;column:id"`
	ProjectID uint   `gorm:"column:project_id;not null;uniqueIndex:idx_agent_backend_project"`
	Backend   string `gorm:"column:backend;not null;uniqueIndex:idx_agent_backend_project"`
	Enabled   bool   `gorm:"column:enabled;not null;default:true"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (legacyAgentBackendConfig) TableName() string { return "agent_backend_configs" }

type legacyResource struct {
	ID          uint   `gorm:"primaryKey;column:id"`
	Kind        string `gorm:"column:kind;not null;index;uniqueIndex:idx_resource_kind_name"`
	Name        string `gorm:"column:name;not null;uniqueIndex:idx_resource_kind_name"`
	Description string `gorm:"column:description"`
	Content     string `gorm:"column:content"`
	Enabled     bool   `gorm:"column:enabled;not null;default:true"`
	PromptScope string `gorm:"column:prompt_scope"`
	SecretRef   string `gorm:"column:secret_ref"`
	Backends    string `gorm:"column:backends"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (legacyResource) TableName() string { return "resources" }

type legacyProjectResource struct {
	ProjectID  uint `gorm:"primaryKey;column:project_id;not null;index"`
	ResourceID uint `gorm:"primaryKey;column:resource_id;not null;index"`
	CreatedAt  time.Time
}

func (legacyProjectResource) TableName() string { return "project_resources" }

type legacySessionPrompt struct {
	SessionID  string `gorm:"primaryKey;column:session_id;not null;index"`
	ResourceID uint   `gorm:"primaryKey;column:resource_id;not null;index"`
	CreatedAt  time.Time
}

func (legacySessionPrompt) TableName() string { return "session_prompts" }

// legacyNote is the shadow type for the notes table created by migration 39
// and dropped again by migration 41 when the notes feature was removed.
type legacyNote struct {
	ID        uint      `gorm:"primaryKey;column:id"`
	ProjectID uint      `gorm:"column:project_id;not null;default:0;index"`
	Title     string    `gorm:"column:title;not null"`
	Content   string    `gorm:"column:content;type:text"`
	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at;index"`
}

func (legacyNote) TableName() string { return "notes" }

// legacyTask is the shadow type for the tasks table as originally created by
// migration 20 and extended by migration 21, keeping the historical columns
// retired from the live Task model.
type legacyTask struct {
	ID                uint       `gorm:"primaryKey;column:id"`
	Title             string     `gorm:"column:title;not null"`
	Description       string     `gorm:"column:description"`
	TaskType          string     `gorm:"column:task_type;not null;default:'standard'"`
	ProjectID         uint       `gorm:"column:project_id;not null;index"`
	Backend           string     `gorm:"column:backend;not null"`
	Model             string     `gorm:"column:model;not null"`
	PromptTemplate    string     `gorm:"column:prompt_template;type:text"`
	ScheduleType      string     `gorm:"column:schedule_type;not null;default:'manual'"`
	ScheduledAt       *time.Time `gorm:"column:scheduled_at"`
	CronExpr          string     `gorm:"column:cron_expr"`
	ScheduleEnabled   bool       `gorm:"column:schedule_enabled;not null;default:false"`
	LastRunAt         *time.Time `gorm:"column:last_run_at"`
	NextRunAt         *time.Time `gorm:"column:next_run_at"`
	LastRunStatus     string     `gorm:"column:last_run_status"`
	Status            string     `gorm:"column:status;not null;default:'active'"`
	OrchestratorModel string     `gorm:"column:orchestrator_model"`
	FlowType          string     `gorm:"column:flow_type"`
	CurrentStep       int        `gorm:"column:current_step"`
	StepStatus        string     `gorm:"column:step_status"`
	IsConfirmed       bool       `gorm:"column:is_confirmed"`
	StepsData         string     `gorm:"column:steps_data;type:text"`
	ActiveSessionID   string     `gorm:"column:active_session_id;index"`
	ExecutionPrompt   string     `gorm:"column:execution_prompt;type:text"`
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

func (legacyTask) TableName() string { return "tasks" }

type legacyManagedResourceFile struct {
	ID              uint   `gorm:"primaryKey;column:id"`
	ProjectID       uint   `gorm:"column:project_id;not null;uniqueIndex:idx_managed_file_target"`
	Backend         string `gorm:"column:backend;not null;uniqueIndex:idx_managed_file_target"`
	Path            string `gorm:"column:path;not null;uniqueIndex:idx_managed_file_target"`
	ManagedHash     string `gorm:"column:managed_hash;not null"`
	BackupPath      string `gorm:"column:backup_path"`
	ResourceVersion string `gorm:"column:resource_version"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (legacyManagedResourceFile) TableName() string { return "managed_resource_files" }

// migrationSteps lists every schema version in order. Each step runs inside
// a transaction together with its schema_migrations record, so a failed
// migration leaves no half-applied state behind.
var migrationSteps = []migrationStep{
	{version: 1, name: "create_settings", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&Setting{})
	}},
	{version: 2, name: "create_auth_sessions", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&AuthSession{})
	}},
	{version: 3, name: "create_workspace_roots", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&legacyWorkspaceRoot{})
	}},
	{version: 4, name: "create_projects", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&Project{})
	}},
	{version: 5, name: "create_agent_backend_configs", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&legacyAgentBackendConfig{})
	}},
	{version: 6, name: "create_agent_instances", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&AgentInstance{})
	}},
	{version: 7, name: "create_agent_sessions", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&AgentSession{})
	}},
	{version: 8, name: "create_resources", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&legacyResource{})
	}},
	{version: 9, name: "create_project_resources", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&legacyProjectResource{})
	}},
	{version: 10, name: "create_session_prompts", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&legacySessionPrompt{})
	}},
	{version: 11, name: "create_managed_resource_files", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&legacyManagedResourceFile{})
	}},
	{version: 12, name: "create_resources_kind_name_index", run: func(tx *gorm.DB) error {
		// A resource's (kind, name) is unique: two resources of the same kind
		// render to the same managed target and would overwrite each other.
		if tx.Migrator().HasIndex(&legacyResource{}, "idx_resource_kind_name") {
			return nil
		}
		return tx.Migrator().CreateIndex(&legacyResource{}, "idx_resource_kind_name")
	}},
	{version: 13, name: "drop_workspace_roots", run: func(tx *gorm.DB) error {
		// Workspace-root authorization was removed: projects may live in any
		// directory the process can access, so the authorization list is dead
		// data. Dropping the table never touches the directories themselves.
		if tx.Migrator().HasTable(&legacyWorkspaceRoot{}) {
			return tx.Migrator().DropTable(&legacyWorkspaceRoot{})
		}
		return nil
	}},
	{version: 14, name: "create_model_services", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&ModelService{})
	}},
	{version: 15, name: "create_model_defs", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&ModelDef{})
	}},
	{version: 16, name: "create_model_defs_service_index", run: func(tx *gorm.DB) error {
		// (service_id, model_id) is unique: the same wire id cannot be listed
		// twice under one service.
		if tx.Migrator().HasIndex(&ModelDef{}, "idx_model_service_wire") {
			return nil
		}
		return tx.Migrator().CreateIndex(&ModelDef{}, "idx_model_service_wire")
	}},
	{version: 17, name: "drop_resource_library", run: func(tx *gorm.DB) error {
		// The resource library and its managed-file synchronization were
		// removed. The tables hold data no code reads any more; dropping them
		// never touches project directories or the secret store. Dependents
		// are dropped before the definitions they reference.
		for _, table := range []any{&legacyManagedResourceFile{}, &legacySessionPrompt{}, &legacyProjectResource{}, &legacyResource{}} {
			if tx.Migrator().HasTable(table) {
				if err := tx.Migrator().DropTable(table); err != nil {
					return err
				}
			}
		}
		return nil
	}},
	{version: 18, name: "drop_agent_backend_configs", run: func(tx *gorm.DB) error {
		// Per-project backend switches were removed: the platform-level agent
		// setting is the only enable/disable. The table holds data no code
		// reads any more, so it is dropped; project directories are untouched.
		if tx.Migrator().HasTable(&legacyAgentBackendConfig{}) {
			return tx.Migrator().DropTable(&legacyAgentBackendConfig{})
		}
		return nil
	}},
	{version: 19, name: "session_owned_by_project_backend_native", run: func(tx *gorm.DB) error {
		// Session ownership is moved from (instance_id, native_session_id) to
		// (project_id, backend, native_session_id). Before dropping the old
		// index and adding the new unique index, deduplicate any existing
		// records that share the same (project_id, backend, native_session_id):
		// keep the most recently updated row (or highest id on tie) and delete
		// the older duplicates.
		dedupSQL := `
			DELETE FROM agent_sessions
			WHERE id IN (
				SELECT a.id FROM agent_sessions a
				JOIN agent_sessions b ON a.project_id = b.project_id
					AND a.backend = b.backend
					AND a.native_session_id = b.native_session_id
					AND (
						a.updated_at < b.updated_at
						OR (a.updated_at = b.updated_at AND a.created_at < b.created_at)
						OR (a.updated_at = b.updated_at AND a.created_at = b.created_at AND a.id < b.id)
					)
			);
		`
		if err := tx.Exec(dedupSQL).Error; err != nil {
			return fmt.Errorf("deduplicate agent_sessions: %w", err)
		}

		// Drop the legacy index on (instance_id, native_session_id).
		_ = tx.Exec("DROP INDEX IF EXISTS idx_agent_session_native").Error

		// Create the new unique index on (project_id, backend, native_session_id).
		if err := tx.Exec(`
			CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_session_project_backend_native
			ON agent_sessions (project_id, backend, native_session_id);
		`).Error; err != nil {
			return fmt.Errorf("create idx_agent_session_project_backend_native: %w", err)
		}
		return nil
	}},
	{version: 20, name: "create_tasks", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&legacyTask{})
	}},
	{version: 21, name: "task_runs_and_execution_prompt", run: func(tx *gorm.DB) error {
		if !tx.Migrator().HasColumn(&legacyTask{}, "execution_prompt") {
			if err := tx.Migrator().AddColumn(&legacyTask{}, "execution_prompt"); err != nil {
				return err
			}
		}
		if !tx.Migrator().HasTable(&TaskRun{}) {
			if err := tx.Migrator().CreateTable(&TaskRun{}); err != nil {
				return err
			}
		}
		return nil
	}},
	{version: 22, name: "add_model_to_agent_sessions", run: func(tx *gorm.DB) error {
		if !tx.Migrator().HasColumn(&AgentSession{}, "model") {
			return tx.Migrator().AddColumn(&AgentSession{}, "model")
		}
		return nil
	}},
	{version: 23, name: "create_prompts", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&Prompt{})
	}},
	{version: 24, name: "refactor_tasks_modular", run: func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&Task{}) {
			if !tx.Migrator().HasColumn(&Task{}, "task_type") {
				if err := tx.Migrator().AddColumn(&Task{}, "task_type"); err != nil {
					return err
				}
				_ = tx.Exec("UPDATE tasks SET task_type = 'standard' WHERE task_type IS NULL OR task_type = ''").Error
			}
			if !tx.Migrator().HasColumn(&Task{}, "prompt_template") {
				if err := tx.Migrator().AddColumn(&Task{}, "prompt_template"); err != nil {
					return err
				}
				if tx.Migrator().HasColumn(&legacyTask{}, "execution_prompt") {
					_ = tx.Exec("UPDATE tasks SET prompt_template = execution_prompt WHERE prompt_template IS NULL OR prompt_template = ''").Error
				}
			}
		}
		return nil
	}},
	{version: 25, name: "create_terminal_servers", run: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&TerminalServer{})
	}},
	{version: 26, name: "create_chats", run: func(tx *gorm.DB) error {
		if err := tx.Migrator().CreateTable(&Chat{}); err != nil {
			return err
		}
		return tx.Migrator().CreateTable(&ChatMessage{})
	}},
	{version: 27, name: "create_chat_groups", run: func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&ChatGroup{}) {
			if err := tx.Migrator().CreateTable(&ChatGroup{}); err != nil {
				return err
			}
		}
		if tx.Migrator().HasTable(&Chat{}) && !tx.Migrator().HasColumn(&Chat{}, "group_id") {
			if err := tx.Migrator().AddColumn(&Chat{}, "group_id"); err != nil {
				return err
			}
			_ = tx.Exec("UPDATE chats SET group_id = 0 WHERE group_id IS NULL").Error
		}
		if tx.Migrator().HasTable(&Chat{}) && !tx.Migrator().HasIndex(&Chat{}, "idx_chats_group") {
			_ = tx.Migrator().CreateIndex(&Chat{}, "idx_chats_group")
		}
		return nil
	}},
	{version: 28, name: "create_agent_models", run: func(tx *gorm.DB) error {
		// Agent model catalogs are persisted snapshots: the platform reads them
		// without touching the backend and replaces them only on an explicit
		// refresh. The metadata table is separate so an empty catalog still
		// remembers when it was synced.
		if !tx.Migrator().HasTable(&AgentModelCatalog{}) {
			if err := tx.Migrator().CreateTable(&AgentModelCatalog{}); err != nil {
				return err
			}
		}
		if !tx.Migrator().HasTable(&AgentModel{}) {
			if err := tx.Migrator().CreateTable(&AgentModel{}); err != nil {
				return err
			}
		}
		if !tx.Migrator().HasIndex(&AgentModel{}, "idx_agent_model_backend_model") {
			if err := tx.Migrator().CreateIndex(&AgentModel{}, "idx_agent_model_backend_model"); err != nil {
				return err
			}
		}
		return nil
	}},
	{version: 29, name: "add_quick_assistant_chat_group", run: func(tx *gorm.DB) error {
		// Pure-chat groups gain a nullable reserved key. The "快捷助手" group
		// is platform-owned: it is seeded once and then protected by the chat
		// service from rename, delete and chat moves.
		if !tx.Migrator().HasTable(&ChatGroup{}) {
			if err := tx.Migrator().CreateTable(&ChatGroup{}); err != nil {
				return err
			}
		}
		if !tx.Migrator().HasColumn(&ChatGroup{}, "system_key") {
			if err := tx.Migrator().AddColumn(&ChatGroup{}, "system_key"); err != nil {
				return err
			}
		}
		if !tx.Migrator().HasIndex(&ChatGroup{}, "idx_chat_group_system_key") {
			if err := tx.Migrator().CreateIndex(&ChatGroup{}, "idx_chat_group_system_key"); err != nil {
				return err
			}
		}
		var count int64
		if err := tx.Model(&ChatGroup{}).
			Where("system_key = ?", "quick-assistant").
			Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			key := "quick-assistant"
			if err := tx.Create(&ChatGroup{Name: "快捷助手", SystemKey: &key}).Error; err != nil {
				return err
			}
		}
		return nil
	}},
	{version: 30, name: "extend_chat_groups_as_assistants", run: func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&ChatGroup{}) {
			if !tx.Migrator().HasColumn(&ChatGroup{}, "default_model_id") {
				if err := tx.Migrator().AddColumn(&ChatGroup{}, "default_model_id"); err != nil {
					return err
				}
			}
			if !tx.Migrator().HasColumn(&ChatGroup{}, "system_prompt") {
				if err := tx.Migrator().AddColumn(&ChatGroup{}, "system_prompt"); err != nil {
					return err
				}
			}
			if !tx.Migrator().HasColumn(&ChatGroup{}, "icon") {
				if err := tx.Migrator().AddColumn(&ChatGroup{}, "icon"); err != nil {
					return err
				}
			}
			if !tx.Migrator().HasColumn(&ChatGroup{}, "show_in_float") {
				if err := tx.Migrator().AddColumn(&ChatGroup{}, "show_in_float"); err != nil {
					return err
				}
			}
			// 解锁现有固定组：清空 system_key，解除固定组限制
			if tx.Migrator().HasColumn(&ChatGroup{}, "system_key") {
				_ = tx.Exec("UPDATE chat_groups SET system_key = NULL").Error
			}
		}
		if tx.Migrator().HasTable(&Chat{}) {
			if !tx.Migrator().HasColumn(&Chat{}, "system_prompt") {
				if err := tx.Migrator().AddColumn(&Chat{}, "system_prompt"); err != nil {
					return err
				}
			}
		}
		return nil
	}},
	{version: 31, name: "create_service_proxies", run: func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&ServiceProxy{}) {
			if err := tx.Migrator().CreateTable(&ServiceProxy{}); err != nil {
				return err
			}
		}
		return nil
	}},
	{version: 32, name: "add_enabled_to_agent_models", run: func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&AgentModel{}) {
			if !tx.Migrator().HasColumn(&AgentModel{}, "enabled") {
				if err := tx.Migrator().AddColumn(&AgentModel{}, "enabled"); err != nil {
					return err
				}
				if err := tx.Model(&AgentModel{}).Where("enabled IS NULL").Update("enabled", true).Error; err != nil {
					return err
				}
			}
		}
		return nil
	}},
	{version: 33, name: "extend_chat_groups_platform_management", run: func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&ChatGroup{}) {
			if !tx.Migrator().HasColumn(&ChatGroup{}, "enable_platform_tools") {
				if err := tx.Migrator().AddColumn(&ChatGroup{}, "enable_platform_tools"); err != nil {
					return err
				}
			}
			if !tx.Migrator().HasColumn(&ChatGroup{}, "max_tool_steps") {
				if err := tx.Migrator().AddColumn(&ChatGroup{}, "max_tool_steps"); err != nil {
					return err
				}
			}
			_ = tx.Exec("UPDATE chat_groups SET enable_platform_tools = 0 WHERE enable_platform_tools IS NULL").Error
			_ = tx.Exec("UPDATE chat_groups SET max_tool_steps = 5 WHERE max_tool_steps IS NULL OR max_tool_steps <= 0").Error
		}
		return nil
	}},
	{version: 34, name: "create_flow_tasks_tables", run: func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&FlowRole{}) {
			if err := tx.Migrator().CreateTable(&FlowRole{}); err != nil {
				return err
			}
		}
		if !tx.Migrator().HasTable(&FlowRun{}) {
			if err := tx.Migrator().CreateTable(&FlowRun{}); err != nil {
				return err
			}
		}
		if !tx.Migrator().HasTable(&FlowMessage{}) {
			if err := tx.Migrator().CreateTable(&FlowMessage{}); err != nil {
				return err
			}
		}
		if tx.Migrator().HasTable(&Task{}) {
			if !tx.Migrator().HasColumn(&Task{}, "orchestrator_model") {
				if err := tx.Migrator().AddColumn(&Task{}, "orchestrator_model"); err != nil {
					return err
				}
			}
		}
		return nil
	}},
	{version: 35, name: "prompt_types_and_roles_management", run: func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&Prompt{}) {
			if !tx.Migrator().HasColumn(&Prompt{}, "type") {
				if err := tx.Migrator().AddColumn(&Prompt{}, "type"); err != nil {
					return err
				}
			}
			_ = tx.Exec("UPDATE prompts SET type = 'role' WHERE type IS NULL OR type = ''").Error
		}

		if !tx.Migrator().HasTable(&AgentRole{}) {
			if err := tx.Migrator().CreateTable(&AgentRole{}); err != nil {
				return err
			}
		}

		if tx.Migrator().HasTable(&FlowRole{}) {
			_ = tx.Exec(`
				INSERT INTO agent_roles (id, name, description, backend, model, prompt_id, system_prompt, icon, color, created_at, updated_at)
				SELECT id, name, description, backend, model, 0, system_prompt, icon, color, created_at, updated_at
				FROM flow_roles
				WHERE id NOT IN (SELECT id FROM agent_roles)
			`).Error
			if !tx.Migrator().HasColumn(&FlowRole{}, "prompt_id") {
				_ = tx.Migrator().AddColumn(&FlowRole{}, "prompt_id")
			}
		}

		if tx.Migrator().HasTable(&ChatGroup{}) {
			if !tx.Migrator().HasColumn(&ChatGroup{}, "prompt_id") {
				if err := tx.Migrator().AddColumn(&ChatGroup{}, "prompt_id"); err != nil {
					return err
				}
			}
			_ = tx.Exec("UPDATE chat_groups SET prompt_id = 0 WHERE prompt_id IS NULL").Error
		}

		if tx.Migrator().HasTable(&Chat{}) {
			if !tx.Migrator().HasColumn(&Chat{}, "prompt_id") {
				if err := tx.Migrator().AddColumn(&Chat{}, "prompt_id"); err != nil {
					return err
				}
			}
			_ = tx.Exec("UPDATE chats SET prompt_id = 0 WHERE prompt_id IS NULL").Error
		}

		return nil
	}},
	{version: 36, name: "builtin_agent_transcript", run: func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&BuiltinAgentSession{}) {
			if err := tx.Migrator().CreateTable(&BuiltinAgentSession{}); err != nil {
				return err
			}
		}
		if !tx.Migrator().HasTable(&BuiltinAgentMessage{}) {
			if err := tx.Migrator().CreateTable(&BuiltinAgentMessage{}); err != nil {
				return err
			}
		}
		return nil
	}},
	{version: 37, name: "agent_model_customized_names", run: func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&AgentModel{}) {
			return nil
		}
		if !tx.Migrator().HasColumn(&AgentModel{}, "name_customized") {
			if err := tx.Migrator().AddColumn(&AgentModel{}, "name_customized"); err != nil {
				return err
			}
		}
		// Older snapshots stored the backend's raw model id as the name when
		// the catalog did not expose a display name. Treat exactly that shape
		// as non-customized so the next refresh can adopt the real name, while
		// leaving names an operator may have edited alone.
		return tx.Exec(`
			UPDATE agent_models
			SET name_customized = CASE
				WHEN name IS NULL OR name = '' THEN 0
				WHEN name = model_id THEN 0
				WHEN name = CASE
					WHEN provider IS NOT NULL AND provider <> ''
						AND substr(model_id, 1, length(provider) + 1) = provider || '/'
					THEN substr(model_id, length(provider) + 2)
					ELSE model_id
				END THEN 0
				ELSE 1
			END
		`).Error
	}},
	{version: 38, name: "project_worktrees_and_worktree_scope", run: func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&ProjectWorktree{}) {
			if err := tx.Migrator().CreateTable(&ProjectWorktree{}); err != nil {
				return err
			}
		}
		// Instances and sessions created before worktrees stay on the project's
		// main working directory: 0 is the explicit "main checkout" scope.
		if tx.Migrator().HasTable(&AgentInstance{}) && !tx.Migrator().HasColumn(&AgentInstance{}, "worktree_id") {
			if err := tx.Migrator().AddColumn(&AgentInstance{}, "worktree_id"); err != nil {
				return err
			}
		}
		if tx.Migrator().HasTable(&AgentSession{}) && !tx.Migrator().HasColumn(&AgentSession{}, "worktree_id") {
			if err := tx.Migrator().AddColumn(&AgentSession{}, "worktree_id"); err != nil {
				return err
			}
		}
		return nil
	}},
	{version: 39, name: "create_notes_table", run: func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&legacyNote{}) {
			if err := tx.Migrator().CreateTable(&legacyNote{}); err != nil {
				return err
			}
		}
		return nil
	}},
	{version: 40, name: "create_groups_and_group_tasks", run: func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&Group{}) {
			if err := tx.Migrator().CreateTable(&Group{}); err != nil {
				return err
			}
		}
		if !tx.Migrator().HasTable(&GroupMember{}) {
			if err := tx.Migrator().CreateTable(&GroupMember{}); err != nil {
				return err
			}
		}
		if !tx.Migrator().HasTable(&GroupTask{}) {
			if err := tx.Migrator().CreateTable(&GroupTask{}); err != nil {
				return err
			}
		}
		if tx.Migrator().HasTable(&FlowRun{}) {
			if !tx.Migrator().HasColumn(&FlowRun{}, "group_id") {
				if err := tx.Migrator().AddColumn(&FlowRun{}, "group_id"); err != nil {
					return err
				}
			}
			if !tx.Migrator().HasColumn(&FlowRun{}, "worktree_id") {
				if err := tx.Migrator().AddColumn(&FlowRun{}, "worktree_id"); err != nil {
					return err
				}
			}
		}
		return nil
	}},
	{version: 41, name: "drop_notes_table", run: func(tx *gorm.DB) error {
		// The notes feature was removed from the platform: the table holds
		// nothing but user data no code reads anymore, so it is dropped.
		if tx.Migrator().HasTable(&legacyNote{}) {
			return tx.Migrator().DropTable(&legacyNote{})
		}
		return nil
	}},
	{version: 42, name: "create_bot_channel_tables", run: func(tx *gorm.DB) error {
		for _, model := range []any{&BotChannel{}, &BotChannelContext{}, &BotSessionWatch{}} {
			if !tx.Migrator().HasTable(model) {
				if err := tx.Migrator().CreateTable(model); err != nil {
					return err
				}
			}
		}
		return nil
	}},
	{version: 43, name: "extend_channel_bindings_and_bot_sources", run: func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&Chat{}) {
			for _, col := range []string{"source", "bot_channel_id"} {
				if !tx.Migrator().HasColumn(&Chat{}, col) {
					if err := tx.Migrator().AddColumn(&Chat{}, col); err != nil {
						return err
					}
				}
			}
		}
		if tx.Migrator().HasTable(&AgentSession{}) {
			for _, col := range []string{"source", "bot_channel_id", "permission_mode"} {
				if !tx.Migrator().HasColumn(&AgentSession{}, col) {
					if err := tx.Migrator().AddColumn(&AgentSession{}, col); err != nil {
						return err
					}
				}
			}
		}
		if tx.Migrator().HasTable(&BotChannel{}) {
			for _, col := range []string{
				"target_mode",
				"worktree_id",
				"agent_model",
				"active_session_id",
				"typing_indicator",
				"max_reply_length",
			} {
				if !tx.Migrator().HasColumn(&BotChannel{}, col) {
					if err := tx.Migrator().AddColumn(&BotChannel{}, col); err != nil {
						return err
					}
				}
			}
			// Backfill existing bot channels to assistant mode and default delivery parameters.
			if err := tx.Model(&BotChannel{}).
				Where("target_mode = '' OR target_mode IS NULL").
				Update("target_mode", "assistant").Error; err != nil {
				return err
			}
			if err := tx.Model(&BotChannel{}).
				Where("max_reply_length <= 0").
				Update("max_reply_length", 2000).Error; err != nil {
				return err
			}
			// Mark existing channel-bound chats as bot-sourced so quick assistant history stays isolated.
			if tx.Migrator().HasTable(&Chat{}) {
				if err := tx.Exec(`
					UPDATE chats
					SET source = 'bot',
					    bot_channel_id = COALESCE((SELECT id FROM bot_channels WHERE bot_channels.chat_id = chats.id LIMIT 1), 0)
					WHERE id IN (SELECT chat_id FROM bot_channels WHERE chat_id > 0)
					  AND (source = '' OR source IS NULL)
				`).Error; err != nil {
					return err
				}
			}
		}
		return nil
	}},
	{version: 44, name: "agent_session_kind_and_collab_backfill", run: func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&AgentSession{}) {
			if !tx.Migrator().HasColumn(&AgentSession{}, "kind") {
				if err := tx.Migrator().AddColumn(&AgentSession{}, "kind"); err != nil {
					return err
				}
			}
			// Migrate legacy pseudo-backend rows onto the first-class collab session kind.
			if err := tx.Exec(`
				UPDATE agent_sessions
				SET kind = 'collab', backend = ''
				WHERE backend = 'group-flow'
			`).Error; err != nil {
				return err
			}
			if err := tx.Exec(`
				UPDATE agent_sessions
				SET kind = 'agent'
				WHERE kind IS NULL OR kind = ''
			`).Error; err != nil {
				return err
			}
		}
		return nil
	}},
	{version: 45, name: "add_model_type_and_dimensions", run: func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&ModelDef{}) {
			for _, col := range []string{"model_type", "dimensions"} {
				if !tx.Migrator().HasColumn(&ModelDef{}, col) {
					if err := tx.Migrator().AddColumn(&ModelDef{}, col); err != nil {
						return err
					}
				}
			}
			if err := tx.Exec(`
				UPDATE model_defs
				SET model_type = 'llm'
				WHERE model_type IS NULL OR model_type = ''
			`).Error; err != nil {
				return err
			}
		}
		return nil
	}},
	{version: 46, name: "create_memories_and_mcp_tables", run: func(tx *gorm.DB) error {
		for _, model := range []any{&Memory{}, &MCPServer{}} {
			if !tx.Migrator().HasTable(model) {
				if err := tx.Migrator().CreateTable(model); err != nil {
					return err
				}
			}
		}
		if tx.Migrator().HasTable(&ChatGroup{}) {
			for _, col := range []string{"enable_mcp", "enabled_mcp_servers"} {
				if !tx.Migrator().HasColumn(&ChatGroup{}, col) {
					if err := tx.Migrator().AddColumn(&ChatGroup{}, col); err != nil {
						return err
					}
				}
			}
		}
		if tx.Migrator().HasTable(&BotChannel{}) {
			for _, col := range []string{"enable_mcp", "enabled_mcp_servers"} {
				if !tx.Migrator().HasColumn(&BotChannel{}, col) {
					if err := tx.Migrator().AddColumn(&BotChannel{}, col); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}},
	{version: 47, name: "create_mcp_tool_configs_table", run: func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&MCPToolConfig{}) {
			return tx.Migrator().CreateTable(&MCPToolConfig{})
		}
		return nil
	}},
	{version: 48, name: "create_agent_session_messages_table", run: func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&AgentSessionMessage{}) {
			return tx.Migrator().CreateTable(&AgentSessionMessage{})
		}
		return nil
	}},
	{version: 49, name: "add_execution_mode_to_agent_sessions", run: func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&AgentSession{}) && !tx.Migrator().HasColumn(&AgentSession{}, "execution_mode") {
			return tx.Migrator().AddColumn(&AgentSession{}, "execution_mode")
		}
		return nil
	}},
	{version: 50, name: "create_knowledge_bases_and_system_project_fields", run: func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&Project{}) && !tx.Migrator().HasColumn(&Project{}, "system_key") {
			if err := tx.Migrator().AddColumn(&Project{}, "system_key"); err != nil {
				return err
			}
		}
		if err := tx.Exec(`
			CREATE UNIQUE INDEX IF NOT EXISTS idx_projects_system_key
			ON projects (system_key)
			WHERE system_key != ''
		`).Error; err != nil {
			return err
		}
		if !tx.Migrator().HasTable(&KnowledgeBase{}) {
			return tx.Migrator().CreateTable(&KnowledgeBase{})
		}
		return nil
	}},
	{version: 51, name: "add_form_policy_to_agent_sessions", run: func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&AgentSession{}) && !tx.Migrator().HasColumn(&AgentSession{}, "form_policy") {
			return tx.Migrator().AddColumn(&AgentSession{}, "form_policy")
		}
		return nil
	}},
	{version: 52, name: "add_llm_content_to_chat_messages", run: func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&ChatMessage{}) && !tx.Migrator().HasColumn(&ChatMessage{}, "llm_content") {
			return tx.Migrator().AddColumn(&ChatMessage{}, "llm_content")
		}
		return nil
	}},
}

// Migrate brings the schema to the latest version: it creates the
// schema_migrations bookkeeping table, then applies every pending migration
// step in order and records it. Schema changes are explicit, versioned
// steps; AutoMigrate is never used as the migration strategy.
func Migrate(db *gorm.DB) error {
	if db == nil {
		return errors.New("database: nil gorm.DB")
	}

	if !db.Migrator().HasTable(&schemaMigration{}) {
		if err := db.Migrator().CreateTable(&schemaMigration{}); err != nil {
			return fmt.Errorf("database: create schema_migrations table: %w", err)
		}
	}

	var applied []schemaMigration
	if err := db.Find(&applied).Error; err != nil {
		return fmt.Errorf("database: read schema_migrations: %w", err)
	}
	known := make(map[int64]bool, len(migrationSteps))
	for _, step := range migrationSteps {
		known[step.version] = true
	}
	appliedVersions := make(map[int64]bool, len(applied))
	for _, record := range applied {
		if !known[record.Version] {
			return fmt.Errorf("database: schema_migrations records unknown migration version %d (%s)",
				record.Version, record.Name)
		}
		appliedVersions[record.Version] = true
	}

	for _, step := range migrationSteps {
		if appliedVersions[step.version] {
			continue
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := step.run(tx); err != nil {
				return fmt.Errorf("migration %d_%s: %w", step.version, step.name, err)
			}
			record := schemaMigration{Version: step.version, Name: step.name, AppliedAt: time.Now().UTC()}
			if err := tx.Create(&record).Error; err != nil {
				return fmt.Errorf("record migration %d_%s: %w", step.version, step.name, err)
			}
			return nil
		}); err != nil {
			return fmt.Errorf("database: apply migration: %w", err)
		}
	}
	return nil
}
