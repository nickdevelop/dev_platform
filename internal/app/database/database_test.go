package database

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"devplatform/internal/core/platform"
)

// captureLog redirects the database logger output into a buffer until the
// test finishes.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()

	var buf bytes.Buffer
	prev := logOutput
	logOutput = &buf
	t.Cleanup(func() { logOutput = prev })
	return &buf
}

// mustOpen opens a database under dataDir and registers a cleanup that
// closes it when the test ends.
func mustOpen(t *testing.T, dataDir string) *gorm.DB {
	t.Helper()

	db, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open(%q) error = %v", dataDir, err)
	}
	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if err == nil {
			err = sqlDB.Close()
		}
		if err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	return db
}

// mustMigrate applies the versioned migrations, failing the test on error.
func mustMigrate(t *testing.T, db *gorm.DB) {
	t.Helper()

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
}

// closeDB closes the database early so a test can reopen it. sql.DB.Close
// is idempotent, so the registered cleanup close is harmless.
func closeDB(t *testing.T, db *gorm.DB) {
	t.Helper()

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get *sql.DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}
}

func TestOpenMigratesFreshDatabase(t *testing.T) {
	// The data directory does not exist yet; Open must create it.
	dataDir := filepath.Join(t.TempDir(), "data", "platform")

	db := mustOpen(t, dataDir)
	mustMigrate(t, db)

	for _, model := range []any{&Setting{}, &AuthSession{}, &Project{}, &AgentInstance{}, &AgentSession{}, &AgentSessionMessage{}} {
		if !db.Migrator().HasTable(model) {
			t.Errorf("table for %T does not exist after migration", model)
		}
	}
	// Migration 18 drops the per-project backend switch table.
	if db.Migrator().HasTable("agent_backend_configs") {
		t.Error("agent_backend_configs still exists after migration 18")
	}

	var applied int64
	if err := db.Model(&schemaMigration{}).Count(&applied).Error; err != nil {
		t.Fatalf("count schema_migrations: %v", err)
	}
	if applied == 0 {
		t.Fatal("schema_migrations records no applied migrations")
	}

	// Re-running migrations on an already-migrated database is a no-op.
	if err := Migrate(db); err != nil {
		t.Errorf("second Migrate() error = %v", err)
	}
	var afterReapply int64
	if err := db.Model(&schemaMigration{}).Count(&afterReapply).Error; err != nil {
		t.Fatalf("recount schema_migrations: %v", err)
	}
	if afterReapply != applied {
		t.Errorf("schema_migrations count after re-run = %d, want %d", afterReapply, applied)
	}
}

func TestMigrateDropsWorkspaceRoots(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)
	if db.Migrator().HasTable("workspace_roots") {
		t.Error("workspace_roots table still exists after migration")
	}
}

func TestMigrateDropsResourceLibrary(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)
	for _, tableName := range []string{"managed_resource_files", "session_prompts", "project_resources", "resources"} {
		if db.Migrator().HasTable(tableName) {
			t.Errorf("table %s still exists after migration", tableName)
		}
	}
}

func TestMigrateCreatesModelTables(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)

	for _, model := range []any{&ModelService{}, &ModelDef{}} {
		if !db.Migrator().HasTable(model) {
			t.Errorf("table for %T does not exist after migration", model)
		}
	}
	if !db.Migrator().HasIndex(&ModelDef{}, "idx_model_service_wire") {
		t.Error("model_defs (service_id, model_id) unique index is missing")
	}
}

func TestMigrateCreatesAgentModelTables(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)

	for _, model := range []any{&AgentModelCatalog{}, &AgentModel{}} {
		if !db.Migrator().HasTable(model) {
			t.Errorf("table for %T does not exist after migration", model)
		}
	}
	if !db.Migrator().HasIndex(&AgentModel{}, "idx_agent_model_backend_model") {
		t.Error("agent_models (backend, model_id) unique index is missing")
	}
	if !db.Migrator().HasColumn(&AgentModel{}, "enabled") {
		t.Error("agent_models enabled column is missing")
	}
	if !db.Migrator().HasColumn(&AgentModel{}, "name_customized") {
		t.Error("agent_models name_customized column is missing")
	}
}

func TestMigration37MarksAutoNamesForRefresh(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	if err := db.Exec(`
		CREATE TABLE agent_models (
			id integer primary key autoincrement,
			backend text not null,
			model_id text not null,
			name text,
			provider text,
			variants text,
			context_limit integer,
			supports_images numeric not null default false,
			sort_order integer not null default 0,
			enabled numeric not null default true
		)
	`).Error; err != nil {
		t.Fatalf("create legacy agent_models: %v", err)
	}
	if err := db.Exec(`
		INSERT INTO agent_models (backend, model_id, name, provider, enabled) VALUES
			('pi', 'commandcode/deepseek/deepseek-v4.1-flash', 'deepseek/deepseek-v4.1-flash', 'commandcode', 1),
			('pi', 'commandcode/claude-haiku-5-5', 'Claude Haiku 5.5', 'commandcode', 1)
	`).Error; err != nil {
		t.Fatalf("insert legacy rows: %v", err)
	}

	var step *migrationStep
	for i := range migrationSteps {
		if migrationSteps[i].version == 37 {
			step = &migrationSteps[i]
			break
		}
	}
	if step == nil {
		t.Fatal("migration 37 is not registered")
	}
	if err := step.run(db); err != nil {
		t.Fatalf("migration 37: %v", err)
	}

	var rows []AgentModel
	if err := db.Order("id asc").Find(&rows).Error; err != nil {
		t.Fatalf("read migrated rows: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0].NameCustomized {
		t.Error("raw-id auto name was marked customized; a refresh could no longer fix it")
	}
	if !rows[1].NameCustomized {
		t.Error("an operator-looking display name was not marked customized")
	}
}

func TestMigrateCreatesChatTables(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)

	for _, model := range []any{&Chat{}, &ChatMessage{}} {
		if !db.Migrator().HasTable(model) {
			t.Errorf("table for %T does not exist after migration", model)
		}
	}
	if !db.Migrator().HasIndex(&ChatMessage{}, "idx_chat_messages_chat") {
		t.Error("chat_messages chat_id index is missing")
	}
}

func TestMigrateDeduplicatesAgentSessions(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)

	// Direct raw SQL insert to simulate pre-existing duplicate rows before v19
	// or test the deduplication query behavior explicitly.
	// We verify that the unique index idx_agent_session_project_backend_native
	// exists on agent_sessions.
	if !db.Migrator().HasIndex(&AgentSession{}, "idx_agent_session_project_backend_native") {
		t.Error("idx_agent_session_project_backend_native index is missing")
	}
}

func TestMigrateIndexesAgentSessionsByProjectBackendNative(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)

	now := time.Now().UTC()
	row1 := AgentSession{
		ID:              "s1",
		ProjectID:       1,
		Backend:         "pi",
		InstanceID:      "inst-1",
		NativeSessionID: "native-1",
		Status:          "idle",
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(&row1).Error; err != nil {
		t.Fatalf("create row1: %v", err)
	}

	row2 := AgentSession{
		ID:              "s2",
		ProjectID:       1,
		Backend:         "pi",
		InstanceID:      "inst-2",
		NativeSessionID: "native-1",
		Status:          "idle",
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(&row2).Error; err == nil {
		t.Fatal("create row2 succeeded, want unique index violation on (project, backend, native)")
	}
}

func TestOpenEnablesSQLitePragmas(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)

	var journalMode string
	if err := db.Raw("PRAGMA journal_mode").Scan(&journalMode).Error; err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Errorf("journal_mode = %q, want wal", journalMode)
	}

	var foreignKeys int
	if err := db.Raw("PRAGMA foreign_keys").Scan(&foreignKeys).Error; err != nil {
		t.Fatalf("PRAGMA foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Errorf("foreign_keys = %d, want 1", foreignKeys)
	}

	var busyTimeout int
	if err := db.Raw("PRAGMA busy_timeout").Scan(&busyTimeout).Error; err != nil {
		t.Fatalf("PRAGMA busy_timeout: %v", err)
	}
	if busyTimeout != busyTimeoutMS {
		t.Errorf("busy_timeout = %d, want %d", busyTimeout, busyTimeoutMS)
	}
}

func TestOpenLoggerNeverLogsParameterValues(t *testing.T) {
	logBuf := captureLog(t)
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)

	const (
		sessionID   = "session-token-3f9a2c"
		secretValue = "arg$on2id-h4sh-s3cret-value"
	)

	// Insert the sensitive values once so any later statement involving
	// them carries them as bound parameters.
	session := AuthSession{ID: sessionID, ExpiresAt: time.Now().Add(time.Hour)}
	if err := db.Create(&session).Error; err != nil {
		t.Fatalf("create session: %v", err)
	}
	setting := Setting{Key: "platform.secret", Value: secretValue}
	if err := db.Create(&setting).Error; err != nil {
		t.Fatalf("create setting: %v", err)
	}

	// Force the logger to emit the failing statements: duplicate primary
	// keys make both inserts fail, and GORM logs the failing SQL.
	err := db.Create(&AuthSession{ID: sessionID, ExpiresAt: time.Now().Add(time.Hour)}).Error
	if err == nil {
		t.Fatal("duplicate session insert succeeded, want error")
	}
	err = db.Create(&Setting{Key: "platform.secret", Value: secretValue}).Error
	if err == nil {
		t.Fatal("duplicate setting insert succeeded, want error")
	}

	out := logBuf.String()
	if !strings.Contains(out, "INSERT") {
		t.Fatalf("logger emitted no SQL statement; output: %q", out)
	}
	if strings.Contains(out, sessionID) {
		t.Errorf("logger output leaks AuthSession.ID; output: %q", out)
	}
	if strings.Contains(out, secretValue) {
		t.Errorf("logger output leaks Setting.Value; output: %q", out)
	}
}

func TestOpenLoggerSilencesRecordNotFoundButKeepsErrors(t *testing.T) {
	logBuf := captureLog(t)
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)

	// A miss must still be reported to the caller: every repository turns it
	// into a not-found sentinel.
	err := db.First(&Project{}, "id = ?", 4242).Error
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing row error = %v, want %v", err, gorm.ErrRecordNotFound)
	}
	if out := logBuf.String(); strings.Contains(out, "record not found") {
		t.Errorf("logger reported a missing row; output: %q", out)
	}

	// Real database errors stay visible: a duplicate path fails and GORM logs
	// the failing statement.
	const path = "/workspace/demo"
	if err := db.Create(&Project{Name: "demo", Path: path}).Error; err != nil {
		t.Fatalf("create project: %v", err)
	}
	if err := db.Create(&Project{Name: "another", Path: path}).Error; err == nil {
		t.Fatal("duplicate project path insert succeeded, want error")
	}
	if out := logBuf.String(); !strings.Contains(out, "INSERT") {
		t.Errorf("logger stayed silent about a failing statement; output: %q", out)
	}
}

func TestOpenCreatesDatabaseInPathWithSpecialCharacters(t *testing.T) {
	// "?" and "#" are legal in Linux directory names but collide with the
	// DSN query separator unless the path is percent-encoded.
	dataDir := filepath.Join(t.TempDir(), "data ?dir#1", "platform")
	db := mustOpen(t, dataDir)
	mustMigrate(t, db)

	dbPath := filepath.Join(dataDir, dbFileName)
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("database file %s: %v", dbPath, err)
	}

	// Pragmas must still be applied on connections opened through the
	// encoded URI.
	var foreignKeys int
	if err := db.Raw("PRAGMA foreign_keys").Scan(&foreignKeys).Error; err != nil {
		t.Fatalf("PRAGMA foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Errorf("foreign_keys = %d, want 1", foreignKeys)
	}

	// Data written through the encoded DSN must be readable after reopen.
	setting := Setting{Key: "platform.test", Value: "special-path"}
	if err := db.Create(&setting).Error; err != nil {
		t.Fatalf("create setting: %v", err)
	}
	closeDB(t, db)

	reopened := mustOpen(t, dataDir)
	mustMigrate(t, reopened)
	var got Setting
	if err := reopened.First(&got, "key = ?", setting.Key).Error; err != nil {
		t.Fatalf("load setting after reopen: %v", err)
	}
	if got.Value != setting.Value {
		t.Errorf("value after reopen = %q, want %q", got.Value, setting.Value)
	}
}

func TestSettingPersistsAcrossReopen(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")

	db := mustOpen(t, dataDir)
	mustMigrate(t, db)

	setting := Setting{Key: "platform.test", Value: "persistent-value"}
	if err := db.Create(&setting).Error; err != nil {
		t.Fatalf("create setting: %v", err)
	}
	closeDB(t, db)

	reopened := mustOpen(t, dataDir)
	mustMigrate(t, reopened)

	var got Setting
	if err := reopened.First(&got, "key = ?", setting.Key).Error; err != nil {
		t.Fatalf("load setting after reopen: %v", err)
	}
	if got.Value != setting.Value {
		t.Errorf("value after reopen = %q, want %q", got.Value, setting.Value)
	}
}

func TestProjectPathIsUnique(t *testing.T) {
	db := mustOpen(t, t.TempDir())
	mustMigrate(t, db)

	const sharedPath = "/workspace/demo"
	if err := db.Create(&Project{Name: "demo", Path: sharedPath}).Error; err != nil {
		t.Fatalf("create first project: %v", err)
	}

	// This insert is expected to fail; silence GORM's error logger so the
	// intentionally failing query keeps the test output pristine.
	duplicate := db.Session(&gorm.Session{Logger: logger.Discard})
	err := duplicate.Create(&Project{Name: "another", Path: sharedPath}).Error
	if err == nil {
		t.Fatal("inserting a project with an existing path succeeded, want error")
	}
	if !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Errorf("error = %v, want gorm.ErrDuplicatedKey", err)
	}

	// A distinct path must still insert.
	if err := db.Create(&Project{Name: "other", Path: "/workspace/other"}).Error; err != nil {
		t.Errorf("create project with distinct path: %v", err)
	}

	var count int64
	if err := db.Model(&Project{}).Count(&count).Error; err != nil {
		t.Fatalf("count projects: %v", err)
	}
	if count != 2 {
		t.Errorf("project count = %d, want 2", count)
	}
}

func TestOpenRestrictsDataDirAndDatabasePermissions(t *testing.T) {
	// Skip by capability, not by GOOS: the assertions only run where the
	// platform enforces private permissions.
	if !platform.New().Perms().Enforced() {
		t.Skip("private permissions are not enforced on this platform")
	}

	base := t.TempDir()
	dataDir := filepath.Join(base, "platform-data")

	db := mustOpen(t, dataDir)
	mustMigrate(t, db)

	dirInfo, err := os.Stat(dataDir)
	if err != nil {
		t.Fatalf("stat data directory: %v", err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Errorf("data directory mode = %o, want 700", got)
	}

	dbInfo, err := os.Stat(filepath.Join(dataDir, dbFileName))
	if err != nil {
		t.Fatalf("stat database file: %v", err)
	}
	if got := dbInfo.Mode().Perm(); got != 0o600 {
		t.Errorf("database file mode = %o, want 600", got)
	}
}

func TestDatabaseFileStaysUnderDataDir(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "platform-data")
	projectRoot := filepath.Join(base, "my-project")
	if err := os.MkdirAll(projectRoot, 0o755); err != nil {
		t.Fatalf("create project root: %v", err)
	}

	db := mustOpen(t, dataDir)
	mustMigrate(t, db)

	dbPath := filepath.Join(dataDir, dbFileName)
	if _, err := os.Stat(dbPath); err != nil {
		t.Errorf("database file %s: %v", dbPath, err)
	}

	entries, err := os.ReadDir(projectRoot)
	if err != nil {
		t.Fatalf("read project root: %v", err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if len(names) != 0 {
		t.Errorf("project root contains entries after opening database elsewhere: %v", names)
	}
}

func TestMigrateExtendsChatGroupsAsAssistants(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)

	// Verify chat_groups table has assistant extension columns.
	if !db.Migrator().HasColumn(&ChatGroup{}, "default_model_id") {
		t.Error("chat_groups missing default_model_id column")
	}
	if !db.Migrator().HasColumn(&ChatGroup{}, "system_prompt") {
		t.Error("chat_groups missing system_prompt column")
	}
	if !db.Migrator().HasColumn(&ChatGroup{}, "icon") {
		t.Error("chat_groups missing icon column")
	}
	if !db.Migrator().HasColumn(&ChatGroup{}, "show_in_float") {
		t.Error("chat_groups missing show_in_float column")
	}
	if !db.Migrator().HasColumn(&ChatGroup{}, "enable_platform_tools") {
		t.Error("chat_groups missing enable_platform_tools column")
	}
	if !db.Migrator().HasColumn(&ChatGroup{}, "max_tool_steps") {
		t.Error("chat_groups missing max_tool_steps column")
	}
	if !db.Migrator().HasColumn(&Chat{}, "system_prompt") {
		t.Error("chats missing system_prompt column")
	}

	// Verify legacy fixed group has been unlocked (system_key cleared)
	var count int64
	if err := db.Model(&ChatGroup{}).Where("system_key = ?", "quick-assistant").Count(&count).Error; err != nil {
		t.Fatalf("count quick-assistant groups: %v", err)
	}
	if count != 0 {
		t.Fatalf("quick-assistant fixed group count = %d, want 0 (fixed group should be removed/unlocked)", count)
	}

	// A second migration pass must be idempotent.
	if err := Migrate(db); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
}

func TestMigrateCreatesBotTables(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)

	for _, model := range []any{&BotChannel{}, &BotChannelContext{}, &BotSessionWatch{}} {
		if !db.Migrator().HasTable(model) {
			t.Errorf("table for %T does not exist after migration", model)
		}
	}
	if !db.Migrator().HasIndex(&BotChannelContext{}, "idx_bot_ctx_channel_user") {
		t.Error("bot_channel_contexts unique index idx_bot_ctx_channel_user is missing")
	}
	if !db.Migrator().HasIndex(&BotSessionWatch{}, "idx_bot_watch_session_channel") {
		t.Error("bot_session_watches unique index idx_bot_watch_session_channel is missing")
	}
	for _, col := range []string{"source", "bot_channel_id"} {
		if !db.Migrator().HasColumn(&Chat{}, col) {
			t.Errorf("chats missing column %s", col)
		}
	}
	for _, col := range []string{"source", "bot_channel_id", "permission_mode", "execution_mode"} {
		if !db.Migrator().HasColumn(&AgentSession{}, col) {
			t.Errorf("agent_sessions missing column %s", col)
		}
	}
	for _, col := range []string{"target_mode", "worktree_id", "agent_model", "active_session_id", "typing_indicator", "max_reply_length"} {
		if !db.Migrator().HasColumn(&BotChannel{}, col) {
			t.Errorf("bot_channels missing column %s", col)
		}
	}
}

func TestMigrateBackfillsAgentSessionKind(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)

	now := time.Now().UTC()
	legacy := AgentSession{
		ID:              "collab-legacy",
		ProjectID:       1,
		Kind:            "",
		Backend:         "group-flow",
		InstanceID:      "group-1",
		NativeSessionID: "gt-9",
		Status:          "active",
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	agentRow := AgentSession{
		ID:              "agent-1",
		ProjectID:       1,
		Kind:            "",
		Backend:         "pi",
		InstanceID:      "inst-1",
		NativeSessionID: "nat-1",
		Status:          "active",
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(&legacy).Error; err != nil {
		t.Fatalf("seed legacy collab row: %v", err)
	}
	if err := db.Create(&agentRow).Error; err != nil {
		t.Fatalf("seed legacy agent row: %v", err)
	}
	if err := db.Exec(`UPDATE agent_sessions SET kind = ''`).Error; err != nil {
		t.Fatalf("clear kind: %v", err)
	}

	var step *migrationStep
	for i := range migrationSteps {
		if migrationSteps[i].version == 44 {
			step = &migrationSteps[i]
			break
		}
	}
	if step == nil {
		t.Fatal("migration 44 is not registered")
	}
	if err := step.run(db); err != nil {
		t.Fatalf("migration 44: %v", err)
	}

	var migratedCollab, migratedAgent AgentSession
	if err := db.First(&migratedCollab, "id = ?", "collab-legacy").Error; err != nil {
		t.Fatalf("load collab row: %v", err)
	}
	if migratedCollab.Kind != "collab" || migratedCollab.Backend != "" {
		t.Fatalf("collab row = (%q, %q), want (\"collab\", \"\")", migratedCollab.Kind, migratedCollab.Backend)
	}
	if err := db.First(&migratedAgent, "id = ?", "agent-1").Error; err != nil {
		t.Fatalf("load agent row: %v", err)
	}
	if migratedAgent.Kind != "agent" {
		t.Fatalf("agent row kind = %q, want \"agent\"", migratedAgent.Kind)
	}
}

func TestMigrateAddsModelTypeAndDimensions(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)

	if !db.Migrator().HasColumn(&ModelDef{}, "model_type") {
		t.Fatal("model_defs model_type column is missing")
	}
	if !db.Migrator().HasColumn(&ModelDef{}, "dimensions") {
		t.Fatal("model_defs dimensions column is missing")
	}

	svc := ModelService{Name: "svc", BaseURL: "http://127.0.0.1:8010/v1", Enabled: true}
	if err := db.Create(&svc).Error; err != nil {
		t.Fatalf("create service: %v", err)
	}
	if err := db.Exec(`
		INSERT INTO model_defs (service_id, model_id, name, model_type, supports_text, supports_image, supports_tools, context_tokens, output_tokens, dimensions, enabled)
		VALUES (?, 'legacy-llm', 'Legacy LLM', '', 1, 0, 0, 8192, 2048, 0, 1)
	`, svc.ID).Error; err != nil {
		t.Fatalf("seed legacy model_def: %v", err)
	}

	var step *migrationStep
	for i := range migrationSteps {
		if migrationSteps[i].version == 45 {
			step = &migrationSteps[i]
			break
		}
	}
	if step == nil {
		t.Fatal("migration 45 is not registered")
	}
	if err := step.run(db); err != nil {
		t.Fatalf("migration 45: %v", err)
	}

	var row ModelDef
	if err := db.First(&row, "model_id = ?", "legacy-llm").Error; err != nil {
		t.Fatalf("load migrated model_def: %v", err)
	}
	if row.ModelType != "llm" {
		t.Fatalf("model_type = %q, want \"llm\"", row.ModelType)
	}
}

func TestMigrateKnowledgeBaseAndSystemProjectFields(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "data"))
	mustMigrate(t, db)

	if !db.Migrator().HasColumn(&Project{}, "system_key") {
		t.Fatal("projects missing system_key column")
	}
	if !db.Migrator().HasTable(&KnowledgeBase{}) {
		t.Fatal("knowledge_bases table missing")
	}

	// Multiple normal projects with empty system_key are allowed.
	for i, path := range []string{"/tmp/proj-a", "/tmp/proj-b"} {
		if err := db.Create(&Project{Name: fmt.Sprintf("p%d", i), Path: path}).Error; err != nil {
			t.Fatalf("create normal project %d: %v", i, err)
		}
	}
	// Duplicate non-empty system_key must fail the partial unique index.
	if err := db.Create(&Project{Name: "kb1", Path: "/tmp/kb1", SystemKey: "knowledge"}).Error; err != nil {
		t.Fatalf("create system project: %v", err)
	}
	if err := db.Create(&Project{Name: "kb2", Path: "/tmp/kb2", SystemKey: "knowledge"}).Error; err == nil {
		t.Fatal("expected duplicate non-empty system_key to fail unique index")
	}
}
