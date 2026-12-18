package database

import "time"

// Setting keys owned by the platform.
const (
	// SettingKeyPasswordHash holds the Argon2id-encoded platform access
	// password hash. It is never a plaintext password.
	SettingKeyPasswordHash = "auth.password_hash"
)

// Setting stores one platform configuration value addressed by key, so
// platform configuration survives restarts. Table: settings.
type Setting struct {
	Key       string `gorm:"primaryKey;column:key;not null"`
	Value     string `gorm:"column:value"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// AuthSession is one password login session. Issuing, expiring and
// validating sessions is owned by the auth layer built on this model.
// Table: auth_sessions.
type AuthSession struct {
	ID        string    `gorm:"primaryKey;column:id;not null"`
	ExpiresAt time.Time `gorm:"column:expires_at"`
	CreatedAt time.Time
}

// Project is a managed project directory registered with the platform.
// The ID is the stable platform identifier: it survives renames and moves,
// while Path tracks the directory's current location and is unique.
// Table: projects.
type Project struct {
	ID        uint   `gorm:"primaryKey;column:id"`
	Name      string `gorm:"column:name;not null"`
	Path      string `gorm:"column:path;not null;uniqueIndex"`
	SystemKey string `gorm:"column:system_key;size:64;not null;default:''"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ProjectWorktree is one git worktree created by the platform for a project.
// Branch is the branch checked out in the worktree, BaseBranch records what it
// was created from, and Path is the canonical absolute directory. The row is
// the platform's registry only: removing it never deletes the branch. Table:
// project_worktrees.
type ProjectWorktree struct {
	ID         uint   `gorm:"primaryKey;column:id"`
	ProjectID  uint   `gorm:"column:project_id;not null;index;uniqueIndex:idx_project_worktree_branch"`
	Path       string `gorm:"column:path;not null;uniqueIndex"`
	Branch     string `gorm:"column:branch;not null;uniqueIndex:idx_project_worktree_branch"`
	BaseBranch string `gorm:"column:base_branch"`
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// AgentInstance is one platform-managed agent occurrence scoped to a project.
// The ID is the durable platform instance identifier (assigned by the adapter
// that started the instance); Directory is the canonical, already-authorized
// project working directory. Status and Error are copied from the adapter's
// lifecycle so a stopped or failed instance stays diagnosable after the
// backend is gone. Table: agent_instances.
type AgentInstance struct {
	ID        string `gorm:"primaryKey;column:id;not null"`
	ProjectID uint   `gorm:"column:project_id;not null;index"`
	Backend   string `gorm:"column:backend;not null"`
	// WorktreeID scopes the instance to one platform-managed git worktree.
	// 0 means the project's main working directory.
	WorktreeID uint   `gorm:"column:worktree_id;not null;default:0;index"`
	Directory  string `gorm:"column:directory;not null"`
	Status     string `gorm:"column:status;not null"`
	Endpoint   string `gorm:"column:endpoint"`
	Error      string `gorm:"column:error"`
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// AgentSession is the platform's index entry for one agent-native session. It
// stores the mapping the platform owns — its own id, the owning project,
// backend and the agent-native session id — plus the instance currently or
// last hosting it, a display title and a platform status. Normalized transcript
// events are persisted separately in AgentSessionMessage so historical views
// remain readable even when the underlying agent backend is unavailable.
//
// Uniqueness is scoped to (project_id, backend, native_session_id): a native
// session belongs to its project and backend directly, while the instance is
// only its runtime host. Table: agent_sessions.
type AgentSession struct {
	ID        string `gorm:"primaryKey;column:id;not null"`
	ProjectID uint   `gorm:"column:project_id;not null;index;uniqueIndex:idx_agent_session_project_backend_native"`
	// Kind distinguishes standard single-agent sessions ("agent") from platform
	// multi-agent collaborative sessions ("collab").
	Kind    string `gorm:"column:kind;size:32;not null;default:'agent';index"`
	Backend string `gorm:"column:backend;not null;uniqueIndex:idx_agent_session_project_backend_native"`
	// InstanceID is the platform instance currently or last hosting this native
	// session. It is only the runtime host, not part of the session identity.
	InstanceID string `gorm:"column:instance_id;not null;index"`
	// WorktreeID is the platform-managed git worktree the session was created
	// in. 0 means the project's main working directory.
	WorktreeID      uint   `gorm:"column:worktree_id;not null;default:0;index"`
	NativeSessionID string `gorm:"column:native_session_id;not null;uniqueIndex:idx_agent_session_project_backend_native"`
	Title           string `gorm:"column:title"`
	Model           string `gorm:"column:model"`
	Status          string `gorm:"column:status;not null"`
	Source          string `gorm:"column:source;size:32;not null;default:'';index"`
	BotChannelID    uint   `gorm:"column:bot_channel_id;not null;default:0;index"`
	PermissionMode  string `gorm:"column:permission_mode;size:32;not null;default:''"`
	ExecutionMode   string `gorm:"column:execution_mode;size:32;not null;default:''"`
	FormPolicy      string `gorm:"column:form_policy;size:32;not null;default:''"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// TableName pins the session index table name (GORM would otherwise pluralize
// AgentSession to agent_sessions already; pinning keeps it explicit).
func (AgentSession) TableName() string { return "agent_sessions" }

// AgentSessionMessage persists one settled NormalizedEvent belonging to a
// platform AgentSession across any backend. Seq orders events strictly within
// the session so paginated reads and incremental reloads preserve exact order.
// Table: agent_session_messages.
type AgentSessionMessage struct {
	ID        uint   `gorm:"primaryKey;column:id"`
	SessionID string `gorm:"column:session_id;not null;uniqueIndex:idx_agent_session_msg_order,priority:1"`
	Seq       int    `gorm:"column:seq;not null;uniqueIndex:idx_agent_session_msg_order,priority:2"`
	EventType string `gorm:"column:event_type;size:32;not null;index"`
	Role      string `gorm:"column:role;size:32;not null;default:''"`
	Payload   string `gorm:"column:payload;not null"`
	CreatedAt time.Time
}

// TableName pins the session message table name.
func (AgentSessionMessage) TableName() string { return "agent_session_messages" }

// BuiltinAgentSession records one platform-persisted transcript session of the
// embedded agent backend (OwnsSessionData). Unlike the session index, this row
// is the conversation's owning record: the transcript messages below it are
// the agent-native history that ListHistory replays and the settings center
// manages (list and delete).
// Table: agent_builtin_sessions.
type BuiltinAgentSession struct {
	ID        uint   `gorm:"primaryKey;column:id"`
	SessionID string `gorm:"column:session_id;not null;uniqueIndex:idx_builtin_session_id"`
	Directory string `gorm:"column:directory;not null;index"`
	Title     string `gorm:"column:title"`
	Model     string `gorm:"column:model"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName pins the transcript session table name.
func (BuiltinAgentSession) TableName() string { return "agent_builtin_sessions" }

// BuiltinAgentMessage is one transcript record of a builtin session. Kind
// discriminates the record (user/assistant/thinking/tool_call/tool_result/
// error); Content carries the text body and Payload the full JSON payload the
// agent loop needs to rebuild an LLM context. Tool call arguments and tool
// outputs are raw; events publish the same raw payloads.
// Table: agent_builtin_messages.
type BuiltinAgentMessage struct {
	ID        uint   `gorm:"primaryKey;column:id"`
	SessionID string `gorm:"column:session_id;not null;uniqueIndex:idx_builtin_message_order,priority:1"`
	Seq       int    `gorm:"column:seq;not null;uniqueIndex:idx_builtin_message_order,priority:2"`
	Kind      string `gorm:"column:kind;not null;index"`
	Content   string `gorm:"column:content"`
	Payload   string `gorm:"column:payload"`
	CreatedAt time.Time
}

// TableName pins the transcript message table name.
func (BuiltinAgentMessage) TableName() string { return "agent_builtin_messages" }

// ModelService is one OpenAI-compatible model service the operator configured.
// The API key is never stored here: SecretRef is an opaque reference into the
// platform-private secret store, empty when the service needs no auth.
// Table: model_services.
type ModelService struct {
	ID        uint   `gorm:"primaryKey;column:id"`
	Name      string `gorm:"column:name;not null"`
	BaseURL   string `gorm:"column:base_url;not null"`
	SecretRef string `gorm:"column:secret_ref"`
	Enabled   bool   `gorm:"column:enabled;not null;default:true"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ModelDef is one model offered by a model service. ModelID is the
// service-native identifier (the value sent as "model"); Name is the display
// name; ModelType distinguishes chat/reasoning LLMs ("llm") from vector
// embedding models ("embedding"). The pair (service_id, model_id) is unique
// so a service cannot list the same wire id twice. Table: model_defs.
type ModelDef struct {
	ID            uint   `gorm:"primaryKey;column:id"`
	ServiceID     uint   `gorm:"column:service_id;not null;index;uniqueIndex:idx_model_service_wire"`
	ModelID       string `gorm:"column:model_id;not null;uniqueIndex:idx_model_service_wire"`
	Name          string `gorm:"column:name;not null"`
	ModelType     string `gorm:"column:model_type;size:32;not null;default:'llm'"`
	SupportsText  bool   `gorm:"column:supports_text;not null;default:true"`
	SupportsImage bool   `gorm:"column:supports_image;not null;default:false"`
	SupportsTools bool   `gorm:"column:supports_tools;not null;default:false"`
	ContextTokens int    `gorm:"column:context_tokens;not null;default:0"`
	OutputTokens  int    `gorm:"column:output_tokens;not null;default:0"`
	Dimensions    int    `gorm:"column:dimensions;not null;default:0"`
	Enabled       bool   `gorm:"column:enabled;not null;default:true"`
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// AgentModel is one persisted model offered by an agent backend. The row is a
// read-only snapshot of what the backend reported on the last explicit refresh,
// never a platform-owned model definition: the backend remains the owner and
// the platform only caches its catalog so reads do not touch the backend.
// Table: agent_models.
type AgentModel struct {
	ID      uint   `gorm:"primaryKey;column:id"`
	Backend string `gorm:"column:backend;not null;uniqueIndex:idx_agent_model_backend_model"`
	ModelID string `gorm:"column:model_id;not null;uniqueIndex:idx_agent_model_backend_model"`
	Name    string `gorm:"column:name"`
	// NameCustomized records that an operator explicitly edited the display
	// name. A refresh keeps such a name; otherwise the backend's latest name is
	// adopted, so a catalog that first reported only an id can gain a display
	// name later.
	NameCustomized bool   `gorm:"column:name_customized;not null;default:false"`
	Provider       string `gorm:"column:provider"`
	Variants       string `gorm:"column:variants"`
	ContextLimit   *int   `gorm:"column:context_limit"`
	SupportsImages bool   `gorm:"column:supports_images;not null;default:false"`
	SortOrder      int    `gorm:"column:sort_order;not null;default:0"`
	Enabled        bool   `gorm:"column:enabled;not null;default:true"`
}

// TableName pins the agent model table name.
func (AgentModel) TableName() string { return "agent_models" }

// AgentModelCatalog records when a backend's model snapshot was last synced.
// It exists separately from AgentModel so an empty catalog still remembers its
// sync time. Table: agent_model_catalogs.
type AgentModelCatalog struct {
	Backend  string    `gorm:"primaryKey;column:backend;not null"`
	SyncedAt time.Time `gorm:"column:synced_at"`
}

// TableName pins the agent model catalog table name.
func (AgentModelCatalog) TableName() string { return "agent_model_catalogs" }

// ChatGroup is one platform-owned pure-chat conversation group / assistant.
// It organizes conversations into logical categories and acts as an assistant
// definition with its own default model, system prompt, icon and floating button presence.
// Table: chat_groups.
type ChatGroup struct {
	ID                  uint   `gorm:"primaryKey;column:id"`
	Name                string `gorm:"column:name;not null"`
	DefaultModelID      uint   `gorm:"column:default_model_id;not null;default:0"`
	PromptID            uint   `gorm:"column:prompt_id;not null;default:0;index:idx_chat_groups_prompt"`
	SystemPrompt        string `gorm:"column:system_prompt;type:text"`
	Icon                string `gorm:"column:icon;size:32"`
	ShowInFloat         bool   `gorm:"column:show_in_float;not null;default:false"`
	EnablePlatformTools bool   `gorm:"column:enable_platform_tools;not null;default:false"`
	MaxToolSteps        int    `gorm:"column:max_tool_steps;not null;default:5"`
	EnableMCP           bool   `gorm:"column:enable_mcp;not null;default:false"`
	EnabledMCPServers   string `gorm:"column:enabled_mcp_servers;type:text"`
	// SystemKey was used for legacy platform-reserved groups. It is now kept
	// nullable and unused as fixed groups are removed.
	SystemKey *string `gorm:"column:system_key;size:64;uniqueIndex:idx_chat_group_system_key"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName pins the chat group table name.
func (ChatGroup) TableName() string { return "chat_groups" }

// Chat is one platform-owned pure-chat conversation. It is deliberately
// unrelated to projects, agent instances and agent sessions: a chat belongs
// only to the platform and the model it was created with. ModelName is a
// snapshot so history stays readable after a model definition is removed.
// Table: chats.
type Chat struct {
	ID           uint   `gorm:"primaryKey;column:id"`
	GroupID      uint   `gorm:"column:group_id;not null;default:0;index:idx_chats_group"`
	Title        string `gorm:"column:title;not null"`
	ModelID      uint   `gorm:"column:model_id;not null"`
	ModelName    string `gorm:"column:model_name;not null"`
	PromptID     uint   `gorm:"column:prompt_id;not null;default:0"`
	SystemPrompt string `gorm:"column:system_prompt;type:text"`
	Source       string `gorm:"column:source;size:32;not null;default:'';index"`
	BotChannelID uint   `gorm:"column:bot_channel_id;not null;default:0;index"`
	CreatedAt    time.Time
	UpdatedAt    time.Time `gorm:"index:idx_chats_updated"`
}

// TableName pins the chat table name.
func (Chat) TableName() string { return "chats" }

// ChatMessage is one persisted message of a pure-chat conversation. Status is
// the generation lifecycle of an assistant message: pending while the model
// streams, then complete, failed or cancelled. Images and token counts are
// stored as stable JSON/scalar columns so the API never depends on GORM
// internals. Table: chat_messages.
type ChatMessage struct {
	ID           uint   `gorm:"primaryKey;column:id"`
	ChatID       uint   `gorm:"column:chat_id;not null;index:idx_chat_messages_chat"`
	Role         string `gorm:"column:role;not null"`
	Content      string `gorm:"column:content"`
	LLMContent   string `gorm:"column:llm_content"`
	Reasoning    string `gorm:"column:reasoning"`
	Images       string `gorm:"column:images"`
	Status       string `gorm:"column:status;not null"`
	ModelID      uint   `gorm:"column:model_id"`
	ModelName    string `gorm:"column:model_name"`
	ErrorCode    string `gorm:"column:error_code"`
	ErrorMessage string `gorm:"column:error_message"`
	InputTokens  int    `gorm:"column:input_tokens;not null;default:0"`
	OutputTokens int    `gorm:"column:output_tokens;not null;default:0"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// TableName pins the chat message table name.
func (ChatMessage) TableName() string { return "chat_messages" }

// Task is one managed task with template prompt, agent/model binding and scheduling.
// Table: tasks.
type Task struct {
	ID                uint       `gorm:"primaryKey;column:id"`
	Title             string     `gorm:"column:title;not null"`
	Description       string     `gorm:"column:description"`
	TaskType          string     `gorm:"column:task_type;not null;default:'standard'"` // "standard" | "flow"
	ProjectID         uint       `gorm:"column:project_id;not null;index"`
	Backend           string     `gorm:"column:backend;not null"`
	Model             string     `gorm:"column:model;not null"`
	PromptTemplate    string     `gorm:"column:prompt_template;type:text"`
	ScheduleType      string     `gorm:"column:schedule_type;not null;default:'manual'"` // "manual" | "once" | "cron"
	ScheduledAt       *time.Time `gorm:"column:scheduled_at"`
	CronExpr          string     `gorm:"column:cron_expr"`
	ScheduleEnabled   bool       `gorm:"column:schedule_enabled;not null;default:false"`
	LastRunAt         *time.Time `gorm:"column:last_run_at"`
	NextRunAt         *time.Time `gorm:"column:next_run_at"`
	LastRunStatus     string     `gorm:"column:last_run_status"`                  // "idle" | "running" | "success" | "failed"
	Status            string     `gorm:"column:status;not null;default:'active'"` // "active" | "disabled"
	OrchestratorModel string     `gorm:"column:orchestrator_model"`

	// Deprecated: Retained strictly for historical GORM schema migration reflection (versions 21 & 25).
	// Domain logic in internal/app/tasks MUST NOT read or write these fields.
	FlowType        string `gorm:"column:flow_type"`
	CurrentStep     int    `gorm:"column:current_step"`
	StepStatus      string `gorm:"column:step_status"`
	IsConfirmed     bool   `gorm:"column:is_confirmed"`
	StepsData       string `gorm:"column:steps_data;type:text"`
	ActiveSessionID string `gorm:"column:active_session_id;index"`
	ExecutionPrompt string `gorm:"column:execution_prompt;type:text"`

	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName pins the table name for Task.
func (Task) TableName() string { return "tasks" }

// TaskRun records one concrete execution run of a task, especially for transactional tasks
// which spawn a new AgentSession on every run.
// Table: task_runs.
type TaskRun struct {
	ID          uint       `gorm:"primaryKey;column:id"`
	TaskID      uint       `gorm:"column:task_id;not null;index"`
	SessionID   string     `gorm:"column:session_id;not null;index"`
	TriggerType string     `gorm:"column:trigger_type;not null"` // "manual" | "once" | "cron"
	Status      string     `gorm:"column:status;not null"`       // "running" | "success" | "failed"
	Prompt      string     `gorm:"column:prompt;type:text"`
	Error       string     `gorm:"column:error"`
	TriggeredAt time.Time  `gorm:"column:triggered_at;not null"`
	FinishedAt  *time.Time `gorm:"column:finished_at"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TableName pins the table name for TaskRun.
func (TaskRun) TableName() string { return "task_runs" }

// Prompt is a reusable role or flow prompt. It carries no placeholder syntax;
// the agent-session form wraps it in a Role/Flow block when starting a session.
// Table: prompts.
type Prompt struct {
	ID          uint   `gorm:"primaryKey;column:id"`
	Name        string `gorm:"column:name;not null;uniqueIndex"`
	Type        string `gorm:"column:type;not null;default:'role';index:idx_prompts_type"`
	Description string `gorm:"column:description"`
	Content     string `gorm:"column:content;type:text;not null"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TableName pins the table name for Prompt.
func (Prompt) TableName() string { return "prompts" }

// TerminalServer records a server configuration for terminal connections.
// Table: terminal_servers.
type TerminalServer struct {
	ID        uint   `gorm:"primaryKey;column:id"`
	Name      string `gorm:"column:name;not null"`
	Host      string `gorm:"column:host;not null"`
	Port      int    `gorm:"column:port;not null;default:22"`
	Username  string `gorm:"column:username;not null"`
	AuthType  string `gorm:"column:auth_type;not null;default:'password'"` // "password" | "key"
	SecretRef string `gorm:"column:secret_ref"`                            // reference in secrets.Store
	IsLocal   bool   `gorm:"column:is_local;not null;default:false"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName pins the table name for TerminalServer.
func (TerminalServer) TableName() string { return "terminal_servers" }

// ServiceProxy records a proxy mapping exposing a local directory or port via a contextpath.
// Table: service_proxies.
type ServiceProxy struct {
	ID        uint   `gorm:"primaryKey;column:id"`
	Name      string `gorm:"column:name;not null"`
	Alias     string `gorm:"column:alias;not null;uniqueIndex"`
	Type      string `gorm:"column:type;not null"` // "directory" | "port"
	Target    string `gorm:"column:target;not null"`
	Enabled   bool   `gorm:"column:enabled;not null;default:true"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName pins the table name for ServiceProxy.
func (ServiceProxy) TableName() string { return "service_proxies" }

// AgentRole defines a global agent role in the platform.
// Table: agent_roles.
type AgentRole struct {
	ID           uint   `gorm:"primaryKey;column:id"`
	Name         string `gorm:"column:name;not null"`
	Description  string `gorm:"column:description"`
	Backend      string `gorm:"column:backend;not null"`
	Model        string `gorm:"column:model;not null"`
	PromptID     uint   `gorm:"column:prompt_id;not null;default:0;index"`
	SystemPrompt string `gorm:"column:system_prompt;type:text"`
	Icon         string `gorm:"column:icon;size:32"`
	Color        string `gorm:"column:color;size:32"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// TableName pins the table name for AgentRole.
func (AgentRole) TableName() string { return "agent_roles" }

// FlowRole defines an agent role in a collaborative flow task.
// Table: flow_roles.
type FlowRole struct {
	ID           uint   `gorm:"primaryKey;column:id"`
	TaskID       uint   `gorm:"column:task_id;not null;default:0;index"`
	Name         string `gorm:"column:name;not null"`
	Description  string `gorm:"column:description"`
	Backend      string `gorm:"column:backend;not null"`
	Model        string `gorm:"column:model;not null"`
	PromptID     uint   `gorm:"column:prompt_id;not null;default:0;index"`
	SystemPrompt string `gorm:"column:system_prompt;type:text"`
	Icon         string `gorm:"column:icon;size:32"`
	Color        string `gorm:"column:color;size:32"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// TableName pins the table name for FlowRole.
func (FlowRole) TableName() string { return "flow_roles" }

// FlowRun records one concrete execution run of a collaborative flow task.
// Table: flow_runs.
type FlowRun struct {
	ID                uint   `gorm:"primaryKey;column:id"`
	TaskID            uint   `gorm:"column:task_id;not null;index"`
	GroupID           uint   `gorm:"column:group_id;not null;default:0;index"`
	ProjectID         uint   `gorm:"column:project_id;not null;index"`
	WorktreeID        uint   `gorm:"column:worktree_id;not null;default:0"`
	Status            string `gorm:"column:status;not null;default:'running'"` // "running" | "waiting_user" | "completed" | "failed" | "cancelled"
	CurrentStep       int    `gorm:"column:current_step;not null;default:0"`
	MaxSteps          int    `gorm:"column:max_steps;not null;default:15"`
	OrchestratorModel string `gorm:"column:orchestrator_model;not null"`
	TriggerType       string `gorm:"column:trigger_type;not null;default:'manual'"` // "manual" | "once" | "cron"
	Prompt            string `gorm:"column:prompt;type:text"`
	Error             string `gorm:"column:error"`
	CreatedAt         time.Time
	UpdatedAt         time.Time
	FinishedAt        *time.Time `gorm:"column:finished_at"`
}

// TableName pins the table name for FlowRun.
func (FlowRun) TableName() string { return "flow_runs" }

// FlowMessage is one persisted message inside a collaborative flow conversation (IM stream).
// Table: flow_messages.
type FlowMessage struct {
	ID           uint   `gorm:"primaryKey;column:id"`
	RunID        uint   `gorm:"column:run_id;not null;index"`
	SenderType   string `gorm:"column:sender_type;not null"` // "user" | "orchestrator" | "agent" | "system"
	SenderName   string `gorm:"column:sender_name;not null"`
	RoleID       uint   `gorm:"column:role_id;not null;default:0"`
	TargetRoleID uint   `gorm:"column:target_role_id;not null;default:0"`
	Content      string `gorm:"column:content;type:text"`
	Reasoning    string `gorm:"column:reasoning;type:text"`
	SessionID    string `gorm:"column:session_id"`                         // related agent session id if coding agent was dispatched
	Status       string `gorm:"column:status;not null;default:'complete'"` // "pending" | "streaming" | "complete" | "failed"
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// TableName pins the table name for FlowMessage.
func (FlowMessage) TableName() string { return "flow_messages" }

// Group defines a collaborative team of agents with an orchestrator brain and member roles.
// Table: groups.
type Group struct {
	ID                 uint      `gorm:"primaryKey;column:id"`
	Name               string    `gorm:"column:name;not null"`
	Description        string    `gorm:"column:description"`
	OrchestratorModel  string    `gorm:"column:orchestrator_model;not null"`
	OrchestratorPrompt string    `gorm:"column:orchestrator_prompt;type:text"`
	Icon               string    `gorm:"column:icon;size:32"`
	Color              string    `gorm:"column:color;size:32"`
	CreatedAt          time.Time `gorm:"column:created_at"`
	UpdatedAt          time.Time `gorm:"column:updated_at"`
}

// TableName pins the table name for Group.
func (Group) TableName() string { return "groups" }

// GroupMember links a role from the global role library (agent_roles) to a group.
// Table: group_members.
type GroupMember struct {
	ID        uint      `gorm:"primaryKey;column:id"`
	GroupID   uint      `gorm:"column:group_id;not null;index"`
	RoleID    uint      `gorm:"column:role_id;not null;index"`
	SortOrder int       `gorm:"column:sort_order;not null;default:0"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

// TableName pins the table name for GroupMember.
func (GroupMember) TableName() string { return "group_members" }

// GroupTask represents a task assigned to a group to be solved by its orchestrator brain and member agents.
// ProjectID and WorktreeID specify the target workspace and git worktree (0 = main worktree).
// Table: group_tasks.
type GroupTask struct {
	ID              uint       `gorm:"primaryKey;column:id"`
	GroupID         uint       `gorm:"column:group_id;not null;index"`
	Title           string     `gorm:"column:title;not null"`
	Description     string     `gorm:"column:description"`
	ProjectID       uint       `gorm:"column:project_id;not null;index"`
	WorktreeID      uint       `gorm:"column:worktree_id;not null;default:0"`
	Prompt          string     `gorm:"column:prompt;type:text;not null"`
	ScheduleType    string     `gorm:"column:schedule_type;not null;default:'manual'"` // "manual" | "once" | "cron"
	ScheduledAt     *time.Time `gorm:"column:scheduled_at"`
	CronExpr        string     `gorm:"column:cron_expr"`
	ScheduleEnabled bool       `gorm:"column:schedule_enabled;not null;default:false"`
	LastRunAt       *time.Time `gorm:"column:last_run_at"`
	NextRunAt       *time.Time `gorm:"column:next_run_at"`
	LastRunStatus   string     `gorm:"column:last_run_status;not null;default:'idle'"`
	Status          string     `gorm:"column:status;not null;default:'active'"` // "active" | "disabled"
	CreatedAt       time.Time  `gorm:"column:created_at"`
	UpdatedAt       time.Time  `gorm:"column:updated_at"`
}

// TableName pins the table name for GroupTask.
func (GroupTask) TableName() string { return "group_tasks" }

// BotChannel stores one configured external IM bot channel (e.g. WeChat iLink).
// Sensitive credentials (bot_token) live in the platform secret store; only
// SecretRef is stored here. Each channel binds a dedicated Chat conversation
// (and its assistant ChatGroup) so both IM users and web workbench users share
// one unified conversation stream. Table: bot_channels.
type BotChannel struct {
	ID               uint       `gorm:"primaryKey;column:id"`
	Name             string     `gorm:"column:name;not null"`
	ChannelType      string     `gorm:"column:channel_type;not null;default:'wechat';index"`
	Enabled          bool       `gorm:"column:enabled;not null;default:false"`
	Status           string     `gorm:"column:status;not null;default:'unconfigured'"`
	LastError        string     `gorm:"column:last_error;type:text"`
	SecretRef        string     `gorm:"column:secret_ref"`
	AccountID        string     `gorm:"column:account_id"`
	TargetMode       string     `gorm:"column:target_mode;size:32;not null;default:'assistant'"`
	ModelID          uint       `gorm:"column:model_id;not null;default:0"`
	PromptID         uint       `gorm:"column:prompt_id;not null;default:0"`
	SystemPrompt     string     `gorm:"column:system_prompt;type:text"`
	DefaultProjectID uint       `gorm:"column:default_project_id;not null;default:0"`
	WorktreeID       uint       `gorm:"column:worktree_id;not null;default:0"`
	DefaultBackend   string     `gorm:"column:default_backend"`
	AgentModel       string     `gorm:"column:agent_model;size:128"`
	ActiveSessionID  string     `gorm:"column:active_session_id;size:64;index"`
	TypingIndicator   bool       `gorm:"column:typing_indicator;not null;default:true"`
	AutoNotify        bool       `gorm:"column:auto_notify;not null;default:true"`
	MaxReplyLength    int        `gorm:"column:max_reply_length;not null;default:2000"`
	EnableMCP         bool       `gorm:"column:enable_mcp;not null;default:false"`
	EnabledMCPServers string     `gorm:"column:enabled_mcp_servers;type:text"`
	ChatGroupID      uint       `gorm:"column:chat_group_id;not null;default:0;index"`
	ChatID           uint       `gorm:"column:chat_id;not null;default:0;index"`
	UpdateCursor     string     `gorm:"column:update_cursor;type:text"`
	LastConnectedAt  *time.Time `gorm:"column:last_connected_at"`
	CreatedAt        time.Time  `gorm:"column:created_at"`
	UpdatedAt        time.Time  `gorm:"column:updated_at"`
}

// TableName pins the table name for BotChannel.
func (BotChannel) TableName() string { return "bot_channels" }

// BotChannelContext persists the latest external reply context token per
// (channel_id, external_user_id) so proactive session notifications survive
// platform restarts. Table: bot_channel_contexts.
type BotChannelContext struct {
	ID             uint      `gorm:"primaryKey;column:id"`
	ChannelID      uint      `gorm:"column:channel_id;not null;uniqueIndex:idx_bot_ctx_channel_user"`
	ExternalUserID string    `gorm:"column:external_user_id;not null;uniqueIndex:idx_bot_ctx_channel_user"`
	ContextToken   string    `gorm:"column:context_token;type:text"`
	LastMessageAt  time.Time `gorm:"column:last_message_at;index"`
	CreatedAt      time.Time `gorm:"column:created_at"`
	UpdatedAt      time.Time `gorm:"column:updated_at"`
}

// TableName pins the table name for BotChannelContext.
func (BotChannelContext) TableName() string { return "bot_channel_contexts" }

// BotSessionWatch tracks agent sessions initiated or subscribed from a bot
// channel so completion summaries can be pushed back to the originating user.
// Table: bot_session_watches.
type BotSessionWatch struct {
	ID             uint      `gorm:"primaryKey;column:id"`
	ChannelID      uint      `gorm:"column:channel_id;not null;index"`
	ExternalUserID string    `gorm:"column:external_user_id;not null"`
	ProjectID      uint      `gorm:"column:project_id;not null;index"`
	SessionID      string    `gorm:"column:session_id;not null;uniqueIndex:idx_bot_watch_session_channel"`
	WatchChannelID uint      `gorm:"column:watch_channel_id;not null;uniqueIndex:idx_bot_watch_session_channel"`
	Status         string    `gorm:"column:status;not null;default:'watching';index"` // "watching" | "notified" | "failed"
	LastError      string    `gorm:"column:last_error;type:text"`
	CreatedAt      time.Time `gorm:"column:created_at"`
	UpdatedAt      time.Time `gorm:"column:updated_at"`
}

// TableName pins the table name for BotSessionWatch.
func (BotSessionWatch) TableName() string { return "bot_session_watches" }

// Memory stores one long-term agent memory entry scoped globally or to a project.
// Table: memories.
type Memory struct {
	ID              uint       `gorm:"primaryKey;column:id"`
	Scope           string     `gorm:"column:scope;size:32;not null;default:'global';index"`
	ProjectID       uint       `gorm:"column:project_id;not null;default:0;index"`
	Category        string     `gorm:"column:category;size:32;not null;default:'fact';index"`
	Title           string     `gorm:"column:title;not null"`
	Content         string     `gorm:"column:content;type:text;not null"`
	Tags            string     `gorm:"column:tags;type:text"`
	Importance      int        `gorm:"column:importance;not null;default:3"`
	Source          string     `gorm:"column:source;size:32;not null;default:'manual'"`
	SourceSessionID string     `gorm:"column:source_session_id;size:128;index"`
	DedupKey        string     `gorm:"column:dedup_key;size:128;index"`
	EmbeddingModel  string     `gorm:"column:embedding_model;size:128"`
	EmbeddingDim    int        `gorm:"column:embedding_dim;not null;default:0"`
	EmbeddingVec    []byte     `gorm:"column:embedding_vec;type:blob"`
	HitCount        int        `gorm:"column:hit_count;not null;default:0"`
	LastUsedAt      *time.Time `gorm:"column:last_used_at"`
	CreatedAt       time.Time  `gorm:"column:created_at"`
	UpdatedAt       time.Time  `gorm:"column:updated_at"`
}

// TableName pins the memory table name.
func (Memory) TableName() string { return "memories" }

// MCPServer stores one configured external MCP server integration.
// Credentials (env vars / HTTP headers) live in secrets.Store via SecretRef.
// Table: mcp_servers.
type MCPServer struct {
	ID               uint      `gorm:"primaryKey;column:id"`
	Slug             string    `gorm:"column:slug;size:64;not null;uniqueIndex"`
	Name             string    `gorm:"column:name;not null"`
	Description      string    `gorm:"column:description;type:text"`
	Transport        string    `gorm:"column:transport;size:32;not null;default:'stdio'"`
	Enabled          bool      `gorm:"column:enabled;not null;default:true"`
	Command          string    `gorm:"column:command"`
	ArgsJSON         string    `gorm:"column:args_json;type:text"`
	Cwd              string    `gorm:"column:cwd"`
	URL              string    `gorm:"column:url"`
	TimeoutSeconds   int       `gorm:"column:timeout_seconds;not null;default:60"`
	EnvSecretRef     string    `gorm:"column:env_secret_ref"`
	HeadersSecretRef string    `gorm:"column:headers_secret_ref"`
	CreatedAt        time.Time `gorm:"column:created_at"`
	UpdatedAt        time.Time `gorm:"column:updated_at"`
}

// TableName pins the MCP server table name.
func (MCPServer) TableName() string { return "mcp_servers" }

// MCPToolConfig stores per-tool enablement, alias, and description overrides
// for both built-in and external MCP servers.
// Table: mcp_tool_configs.
type MCPToolConfig struct {
	ID          uint      `gorm:"primaryKey;column:id"`
	ServerSlug  string    `gorm:"column:server_slug;size:64;not null;uniqueIndex:idx_mcp_tool_slug_raw"`
	RawName     string    `gorm:"column:raw_name;size:128;not null;uniqueIndex:idx_mcp_tool_slug_raw"`
	Enabled     bool      `gorm:"column:enabled;not null;default:true"`
	Alias       string    `gorm:"column:alias;size:128;not null;default:''"`
	Description string    `gorm:"column:description;type:text"`
	CreatedAt   time.Time `gorm:"column:created_at"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
}

// TableName pins the MCP tool config table name.
func (MCPToolConfig) TableName() string { return "mcp_tool_configs" }

// KnowledgeBase stores metadata for a local Markdown knowledge base directory
// under <dataDir>/knowledge/<slug>/. Table: knowledge_bases.
type KnowledgeBase struct {
	ID          uint      `gorm:"primaryKey;column:id"`
	Slug        string    `gorm:"column:slug;size:64;not null;uniqueIndex"`
	Name        string    `gorm:"column:name;not null"`
	Description string    `gorm:"column:description;type:text"`
	IsInbox     bool      `gorm:"column:is_inbox;not null;default:false"`
	SortOrder   int       `gorm:"column:sort_order;not null;default:0"`
	CreatedAt   time.Time `gorm:"column:created_at"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
}

// TableName pins the knowledge base table name.
func (KnowledgeBase) TableName() string { return "knowledge_bases" }



