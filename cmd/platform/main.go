// Command platform runs the AI development platform service.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"devplatform/internal/app/agentdata"
	"devplatform/internal/app/agentmodels"
	"devplatform/internal/app/agentusage"
	"devplatform/internal/app/auth"
	"devplatform/internal/app/bot"
	"devplatform/internal/app/chat"
	"devplatform/internal/app/database"
	"devplatform/internal/app/events"
	"devplatform/internal/app/groups"
	"devplatform/internal/app/instances"
	"devplatform/internal/app/knowledge"
	"devplatform/internal/app/mcp"
	"devplatform/internal/app/memory"
	"devplatform/internal/app/modelconfig"
	"devplatform/internal/app/platformtools"
	"devplatform/internal/app/projects"
	"devplatform/internal/app/prompts"
	"devplatform/internal/app/proxy"
	"devplatform/internal/app/roles"
	platformruntime "devplatform/internal/app/runtime"
	"devplatform/internal/app/secrets"
	"devplatform/internal/app/sessions"
	"devplatform/internal/app/settings"
	"devplatform/internal/app/tasks"
	"devplatform/internal/app/tasks/flow"
	"devplatform/internal/app/terminal"
	"devplatform/internal/core/agents"
	"devplatform/internal/core/channels"
	coremcp "devplatform/internal/core/mcp"
	"devplatform/internal/core/platform"
	"devplatform/internal/providers/agy"
	"devplatform/internal/providers/builtin"
	"devplatform/internal/providers/channels/wechat"
	"devplatform/internal/providers/deepseek"
	"devplatform/internal/providers/opencode"
	"devplatform/internal/providers/pi"
	platformhttp "devplatform/internal/transport/http"
)

// setPasswordCommand is the first-run subcommand that configures the platform
// password from a hidden TTY prompt.
const setPasswordCommand = "set-password"

// mcpStdioCommand runs the unified platform MCP gateway over stdin/stdout.
const mcpStdioCommand = "mcp-stdio"

// dynamicListenAddr tracks the active TCP listen address across startup so
// ephemeral :0 binds update dependent URLs once net.Listen resolves the port.
type dynamicListenAddr struct {
	v atomic.Value
}

func newDynamicListenAddr(initial string) *dynamicListenAddr {
	d := &dynamicListenAddr{}
	d.v.Store(initial)
	return d
}

func (d *dynamicListenAddr) Update(addr string) {
	d.v.Store(addr)
}

func (d *dynamicListenAddr) Get() string {
	v, _ := d.v.Load().(string)
	return v
}

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == setPasswordCommand {
		if err := runSetPassword(args[1:]); err != nil {
			log.Fatalf("%s: %v", setPasswordCommand, err)
		}
		return
	}
	if len(args) > 0 && args[0] == mcpStdioCommand {
		if err := runMCPStdio(args[1:]); err != nil {
			log.Fatalf("%s: %v", mcpStdioCommand, err)
		}
		return
	}
	if err := runServer(args); err != nil {
		log.Fatalf("platform: %v", err)
	}
}

// resolveDataDir resolves where platform data lives: the -data-dir flag
// wins, then PLATFORM_DATA_DIR, then the user config directory, then a
// directory next to the working directory as a last resort.
func resolveDataDir(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	if dir := os.Getenv("PLATFORM_DATA_DIR"); dir != "" {
		return dir
	}
	if base, err := platform.New().Dirs().ConfigDir(); err == nil {
		return filepath.Join(base, "devplatform")
	}
	return filepath.Join(".", "devplatform-data")
}

// resolveListenAddr resolves the address the HTTP service binds: the
// -listen flag wins, then PLATFORM_LISTEN_ADDR (used by deployments and the
// E2E harness, e.g. "127.0.0.1:18080" for localhost-only or ":8080" for LAN
// binding), then the default :8080.
func resolveListenAddr(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	if addr := os.Getenv("PLATFORM_LISTEN_ADDR"); addr != "" {
		return addr
	}
	return ":8080"
}

// resolveWebDir resolves the directory of built web UI assets to serve:
// the -web-dir flag wins, then PLATFORM_WEB_DIR, then the repository build
// output ./web/dist when it has been built. An empty result disables static
// hosting so the service runs as a pure API.
func resolveWebDir(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	if dir := os.Getenv("PLATFORM_WEB_DIR"); dir != "" {
		return dir
	}
	if info, err := os.Stat(filepath.Join("web", "dist", "index.html")); err == nil && !info.IsDir() {
		return filepath.Join("web", "dist")
	}
	return ""
}

// checkBackendWiring fails startup when the registered adapters and the
// descriptor catalog name different backends, so a backend cannot be wired
// without its facts or described without an implementation.
// splitList parses a comma-separated setting, trimming blanks and dropping
// empty entries so a trailing comma is harmless.
func splitList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func checkBackendWiring(registry *agents.Registry, catalog *agents.Catalog) error {
	for _, id := range registry.Backends() {
		if _, ok := catalog.Get(id); !ok {
			return fmt.Errorf("backend %q is registered without a descriptor", id)
		}
	}
	for _, descriptor := range catalog.All() {
		if _, ok := registry.Get(descriptor.ID); !ok {
			return fmt.Errorf("backend %q is described but has no registered adapter", descriptor.ID)
		}
	}
	return nil
}

// openDatabase opens and migrates the platform database.
func openDatabase(dataDir string) (*gorm.DB, error) {
	db, err := database.Open(dataDir)
	if err != nil {
		return nil, err
	}
	if err := database.Migrate(db); err != nil {
		return nil, err
	}
	return db, nil
}

// closeDatabase closes the underlying SQL pool.
func closeDatabase(db *gorm.DB) {
	if db == nil {
		return
	}
	sqlDB, err := db.DB()
	if err == nil {
		_ = sqlDB.Close()
	}
}

// runSetPassword configures the platform password. The password is read from
// the terminal without echo and is never accepted from arguments, the
// environment or logs; an already-configured password is never overwritten.
func runSetPassword(args []string) error {
	fs := flag.NewFlagSet(setPasswordCommand, flag.ContinueOnError)
	dataDir := fs.String("data-dir", "", "platform data directory (default: $PLATFORM_DATA_DIR, then the user config directory)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("refusing to read a password from arguments; run interactively")
	}

	terminal := platform.New().Terminal()
	if !terminal.IsInteractive() {
		return errors.New("requires an interactive terminal")
	}

	first, err := terminal.ReadSecret("New platform password: ")
	if err != nil {
		return fmt.Errorf("read password: %w", err)
	}

	if len(first) == 0 {
		return errors.New("password must not be empty")
	}

	second, err := terminal.ReadSecret("Confirm platform password: ")
	if err != nil {
		return fmt.Errorf("read password confirmation: %w", err)
	}

	if first != second {
		return errors.New("passwords do not match")
	}

	db, err := openDatabase(resolveDataDir(*dataDir))
	if err != nil {
		return err
	}
	defer closeDatabase(db)

	if err := auth.SetPassword(db, first); err != nil {
		return err
	}
	log.Print("platform password configured")
	return nil
}

// runServer starts the HTTP service, wiring the auth service over the
// platform database, holding the data-directory single-instance lock, and
// serving the built web UI from the same origin when available.
func runServer(args []string) error {
	fs := flag.NewFlagSet("platform", flag.ContinueOnError)
	dataDirFlag := fs.String("data-dir", "", "platform data directory (default: $PLATFORM_DATA_DIR, then the user config directory)")
	listenFlag := fs.String("listen", "", "HTTP listen address host:port (default: $PLATFORM_LISTEN_ADDR, then :8080)")
	webDirFlag := fs.String("web-dir", "", "directory of built web UI assets to serve (default: $PLATFORM_WEB_DIR, then ./web/dist when built)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("unexpected arguments; see -h")
	}

	dataDir := resolveDataDir(*dataDirFlag)

	// Refuse unsupported environments (WSL1) before touching anything, and
	// report environment diagnostics to the startup log.
	environment := platform.New().Environment()
	if err := environment.Check(); err != nil {
		return err
	}
	for _, line := range environment.Describe(dataDir) {
		log.Print(line)
	}

	// One platform service per data directory: take the single-instance lock
	// before opening the database, so a second process fails fast with a
	// clear error instead of racing on the same SQLite database.
	lock, err := platformruntime.AcquireLock(dataDir)
	if err != nil {
		return err
	}
	// Release runs after closeDatabase (defers unwind LIFO): the lock is
	// dropped only once the database is closed.
	defer lock.Release()

	db, err := openDatabase(dataDir)
	if err != nil {
		return err
	}
	defer closeDatabase(db)

	authService := auth.NewService(db)
	if configured, err := authService.PasswordConfigured(); err != nil {
		return err
	} else if !configured {
		log.Printf("no platform password configured; set it on first login from localhost or run %q", setPasswordCommand)
	}

	// Route dumps and debug warnings are noise in production logs.
	gin.SetMode(gin.ReleaseMode)

	webDir := resolveWebDir(*webDirFlag)
	if webDir != "" {
		log.Printf("serving web UI from %s", webDir)
	}

	projectService := projects.NewService(db)
	// The catalog is built from the adapter packages' own descriptors before
	// anything reads backend facts, so settings, diagnostics and the API all
	// describe the same backends.
	catalog, err := agents.NewCatalog(opencode.Descriptor, pi.Descriptor, deepseek.Descriptor, builtin.Descriptor, agy.Descriptor)
	if err != nil {
		return fmt.Errorf("build backend catalog: %w", err)
	}
	settingsService := settings.NewService(db, catalog, settings.WithDataDir(dataDir))
	// Backend adapters register themselves explicitly here (or through their
	// own Register helper); there is no package-init side effect, so tests can
	// build an isolated registry. Until an adapter is registered, starting an
	// instance of that backend is refused with a clear error.
	// The platform's OpenAI-compatible model configuration is shared by the
	// pure chat and the embedded builtin agent, so it is built before the
	// adapters register.
	secretStore, err := secrets.NewStore(dataDir)
	if err != nil {
		return fmt.Errorf("open secret store: %w", err)
	}
	modelConfig := modelconfig.NewService(db, secretStore)
	projPathResolver := projectPathResolver{projects: projectService}
	memoryService := memory.NewService(db,
		memory.WithEmbeddingResolver(modelConfig),
		memory.WithLLMResolver(modelConfig),
		memory.WithProjectResolver(projPathResolver),
	)
	defer memoryService.Close()

	listenAddr := resolveListenAddr(*listenFlag)
	activeListenAddr := newDynamicListenAddr(listenAddr)
	registry := agents.NewRegistry()
	mcpService := mcp.NewService(db, secretStore,
		mcp.WithCatalogAndRegistry(catalog, registry),
		mcp.WithListenAddrResolver(activeListenAddr.Get),
	)
	defer mcpService.Close()
	mcpService.RegisterBuiltin(mcp.BuiltinRegistration{
		Slug:        memory.BuiltinProviderSlug,
		Name:        "记忆系统",
		Description: "平台内置全局与项目长期记忆服务（混合检索、自动召回与异步提炼）",
		Provider:    memory.NewMCPProvider(memoryService),
		IsEnabled: func() bool {
			cfg, err := memoryService.GetPolicy()
			return err == nil && cfg.Enabled
		},
	})
	seedMemorySkill(dataDir)
	knowledgeService := knowledge.NewService(
		knowledge.NewRepository(db),
		dataDir,
		knowledge.WithProjectEnsurer(projectService),
		knowledge.WithOrganizerBackend(agents.BackendBuiltin),
	)
	if err := knowledgeService.Bootstrap(); err != nil {
		return fmt.Errorf("bootstrap knowledge base: %w", err)
	}
	mcpService.RegisterBuiltin(mcp.BuiltinRegistration{
		Slug:        knowledge.BuiltinMCPProviderSlug,
		Name:        "知识库",
		Description: "平台内置知识库收集箱写入服务（按指令将报告/结论保存为 Markdown）",
		Provider:    knowledge.NewMCPProvider(knowledgeService),
	})
	// Register the installed backends. Registration only constructs the
	// adapter; it never probes or starts a backend, so a missing binary is
	// reported when an instance is started, not at boot.
	piExtensions := splitList(os.Getenv("PI_EXTENSIONS"))
	if err := registry.Register(agents.BackendPi, pi.New(pi.Options{
		ResolveExecutable: func() string { return settingsService.Executable(agents.BackendPi) },
		// Extensions lists operator-provided pi extensions, passed to every RPC
		// child. The platform deliberately installs no approval extension of
		// its own: pi core has no built-in tool approval, so platform sessions
		// keep the same default behavior as the CLI.
		Extensions: piExtensions,
		// DataDir is the platform data directory where authoritative files like AGENTS.md live.
		DataDir: dataDir,
	})); err != nil {
		return fmt.Errorf("register pi adapter: %w", err)
	}
	if err := registry.Register(agents.BackendOpenCodeV2, opencode.New(opencode.Options{
		ResolveExecutable:  func() string { return settingsService.Executable(agents.BackendOpenCodeV2) },
		PermissionMode:     func() string { return settingsService.AgentPermissionMode(agents.BackendOpenCodeV2) },
		ResolveIdleTimeout: func() time.Duration { return settingsService.AgentIdleTimeout(agents.BackendOpenCodeV2) },
		ResolveMCPGateway:  mcpService.GatewayConfig,
		DataDir:            dataDir,
		WorkDir:            dataDir,
	})); err != nil {
		return fmt.Errorf("register opencode adapter: %w", err)
	}
	if err := registry.Register(agents.BackendDeepSeek, deepseek.New(deepseek.Options{
		ResolveExecutable:  func() string { return settingsService.Executable(agents.BackendDeepSeek) },
		ResolveIdleTimeout: func() time.Duration { return settingsService.AgentIdleTimeout(agents.BackendDeepSeek) },
		WorkDir:            dataDir,
	})); err != nil {
		return fmt.Errorf("register deepseek adapter: %w", err)
	}
	if err := registry.Register(agents.BackendAgy, agy.New(agy.Options{
		ResolveExecutable:  func() string { return settingsService.Executable(agents.BackendAgy) },
		PermissionMode:     func() string { return settingsService.AgentPermissionMode(agents.BackendAgy) },
		HistoryMode:        func() string { return settingsService.AgentHistoryMode(agents.BackendAgy) },
		ResolveIdleTimeout: func() time.Duration { return settingsService.AgentIdleTimeout(agents.BackendAgy) },
		ResolveMCPGateway:  mcpService.GatewayConfig,
		DataDir:            dataDir,
		WorkDir:            dataDir,
	})); err != nil {
		return fmt.Errorf("register agy adapter: %w", err)
	}
	builtinAdapter := builtin.New(builtin.Options{
		// TranscriptStore persists the builtin agent's sessions in the
		// platform database. Built separately from the HTTP agentData service
		// because the session index purger and activity gate depend on
		// sessionService and builtinAdapter constructed below.
		TranscriptStore: newBuiltinTranscriptStore(agentdata.NewService(db)),
		// ModelResolver shares the platform's OpenAI-compatible services.
		ModelResolver: newBuiltinModelResolver(modelConfig),
		// DataDir holds platform-level AGENTS.md and skills/.
		DataDir: dataDir,
		// AgentGlobalPrompt re-reads dataDir/AGENTS.md for every turn.
		AgentGlobalPrompt: func(ctx context.Context) (string, error) {
			general, err := settingsService.AgentGeneral()
			if err != nil {
				return "", err
			}
			return general.SystemPrompt, nil
		},
		// PermissionMode is consulted per turn so operator changes apply at
		// once (confirm asks on the approval cards, auto approves every call).
		PermissionMode: func() string {
			return settingsService.AgentPermissionMode(agents.BackendBuiltin)
		},
		// ResolveMaxTurnSteps is consulted per turn so operator changes apply at once.
		ResolveMaxTurnSteps: func() int {
			if engines, err := settingsService.Engines(); err == nil && engines.Coder.MaxSteps != 0 {
				return engines.Coder.MaxSteps
			}
			return builtin.Descriptor.DefaultMaxTurnSteps
		},
		ResolveSubagentModel: func(role string) string {
			return settingsService.AgentSubagentModel(agents.BackendBuiltin, role)
		},
		ResolveSubagentMaxSteps: func() int {
			if engines, err := settingsService.Engines(); err == nil && engines.Coder.SubagentMaxSteps != 0 {
				return engines.Coder.SubagentMaxSteps
			}
			return builtin.DefaultSubagentMaxSteps
		},
		ExternalTools:  &builtinMCPTools{mcp: mcpService, projects: projPathResolver},
		TurnMemoryHook: &builtinMemoryHook{memory: memoryService},
		PluginProvider: &builtinPluginProvider{settings: settingsService},
	})
	if err := registry.Register(agents.BackendBuiltin, builtinAdapter); err != nil {
		return fmt.Errorf("register builtin adapter: %w", err)
	}
	if err := checkBackendWiring(registry, catalog); err != nil {
		return err
	}
	instanceService := instances.NewService(db, registry, projectService, instances.WithPlatformEnabled(settingsService.Enabled))
	// Unregistering a project stops its live instances first; the instance
	// service is built from the project service, so the link is set here.
	projectService.SetInstanceStopper(instanceService)
	agentModels := agentmodels.NewService(db, registry)
	agentUsage := agentusage.NewService(registry)
	sessionService := sessions.NewService(db, registry, instanceService,
		sessions.WithPlatformEnabled(settingsService.Enabled),
		sessions.WithCatalog(catalog),
		sessions.WithDataDir(dataDir),
		sessions.WithProjectDirectoryResolver(projectService),
		sessions.WithTurnExtractHook(func(projectID uint, sessionID, userText, assistantText string) {
			memoryService.EnqueueExtract(memory.ExtractRequest{
				ProjectID:     projectID,
				SessionID:     sessionID,
				UserText:      userText,
				AssistantText: assistantText,
				SourceLabel:   "agent_session",
			})
		}),
		sessions.WithWorkspaceChangeInspector(func(ctx context.Context, projectID, worktreeID uint) (sessions.WorkspaceChangeSummary, error) {
			var wt []uint
			if worktreeID > 0 {
				wt = []uint{worktreeID}
			}
			summary, err := projectService.WorkspaceChangeStats(ctx, projectID, wt...)
			if err != nil {
				return sessions.WorkspaceChangeSummary{}, err
			}
			out := sessions.WorkspaceChangeSummary{
				IsGit: summary.IsGit,
				Files: make([]sessions.WorkspaceFileChange, 0, len(summary.Files)),
			}
			for _, f := range summary.Files {
				out.Files = append(out.Files, sessions.WorkspaceFileChange{
					Path:      f.Path,
					Status:    f.Status,
					Staged:    f.Staged,
					Additions: f.Additions,
					Deletions: f.Deletions,
					Signature: f.Signature,
				})
			}
			return out, nil
		}),
	)
	defer sessionService.Close()
	mcpService.RegisterBuiltin(mcp.BuiltinRegistration{
		Slug:        sessions.BuiltinMCPProviderSlug,
		Name:        "会话上下文",
		Description: "平台内置会话引用读取服务（短会话直出，长会话导出临时文件按需查阅）",
		Provider:    sessions.NewMCPProvider(sessionService),
	})
	promptRepo := prompts.NewRepository(db)
	promptService := prompts.NewService(promptRepo)
	platformTools := platformtools.NewExecutor(projectService, promptService, sessionService).Configure(
		platformtools.WithWorktreeLister(projectService),
		platformtools.WithSessionController(sessionService),
		platformtools.WithModelCatalogLister(agentModels),
	)

	rolesRepo := roles.NewRepository(db)
	rolesService := roles.NewService(rolesRepo, promptService)

	chatService := chat.NewService(
		db,
		modelConfig,
		chat.WithToolExecutor(platformTools),
		chat.WithScopedToolBuilder(&chatScopedToolBuilder{mcp: mcpService}),
		chat.WithMemoryHook(&chatMemoryHook{memory: memoryService}),
		chat.WithPromptReader(promptService),
		chat.WithKnowledgeReader(&chatKnowledgeReader{knowledge: knowledgeService}),
		chat.WithPromptPolishEnabled(func() bool {
			cfg, err := settingsService.PromptPolish()
			return err == nil && cfg.Enabled
		}),
		chat.WithDefaultMaxSteps(func() int {
			if engines, err := settingsService.Engines(); err == nil && engines.Steward.MaxSteps != 0 {
				return engines.Steward.MaxSteps
			}
			return 5
		}),
		chat.WithPlatformToolsGate(func() bool {
			if engines, err := settingsService.Engines(); err == nil {
				return engines.Steward.EnablePlatformTools
			}
			return true
		}),
	)
	if err := chatService.EnsureBuiltinGroups(); err != nil {
		return fmt.Errorf("ensure builtin chat groups: %w", err)
	}
	settingsService.SetPromptPolishModelAccessor(chatService)
	// Cancel in-flight generations before the database closes. Defers unwind
	// LIFO, so this runs before the database close registered earlier.
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		chatService.Close(closeCtx)
	}()

	taskRepo := tasks.NewRepository(db)
	taskService := tasks.NewService(taskRepo, sessionService)
	sessionService.SetTaskSessionIDsProvider(func() ([]string, error) {
		return taskService.GetTaskSessionIDs(0)
	})
	flowEngine := flow.NewEngine(taskRepo, sessionService, modelConfig, chat.NewOpenAICompleter(), flow.NewEventBus())
	flowEngine.SetMaxStepsResolver(func() int {
		if engines, err := settingsService.Engines(); err == nil && engines.Orchestrator.MaxSteps != 0 {
			return engines.Orchestrator.MaxSteps
		}
		return 20
	})
	taskService.SetFlowController(flowEngine)

	groupRepo := groups.NewRepository(db)
	groupService := groups.NewService(groupRepo)
	groupProvider := groups.NewProvider(groupRepo)
	flowEngine.SetGroupProvider(groupProvider)
	groupService.SetFlowController(flowEngine)
	groupService.SetSessionIndexer(sessionService)
	platformTools.Configure(platformtools.WithTeamController(groupService))

	// Reconcile orphaned instances and tasks left in running states from a prior process.
	reconcileCtx, reconcileCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if n, err := instanceService.ReconcileOrphans(reconcileCtx); err == nil && n > 0 {
		log.Printf("reconciled %d orphaned agent instance(s) from previous platform process", n)
	}
	if n, err := taskService.ReconcileOrphans(reconcileCtx); err == nil && n > 0 {
		log.Printf("reconciled %d orphaned task run(s) from previous platform process", n)
	}
	reconcileCancel()

	taskScheduler := tasks.NewScheduler(taskService, 10*time.Second)
	taskScheduler.Start()
	defer taskScheduler.Stop()

	terminalRepo := terminal.NewRepository(db)
	terminalService := terminal.NewService(terminalRepo, secretStore, platform.New())
	defer terminalService.Close()

	proxyRepo := proxy.NewRepository(db)
	proxyService := proxy.NewService(proxyRepo)

	eventsMgr := events.NewManager()
	eventsService := events.NewService(eventsMgr)
	eventsMgr.RegisterHandler(events.ChannelSessions, sessionService)
	eventsMgr.RegisterHandler(events.ChannelChat, chatService)
	eventsMgr.RegisterHandler(events.ChannelTasks, taskService)
	sessionService.SetEventsManager(eventsMgr)
	chatService.SetEventsManager(eventsMgr)
	taskService.SetEventsManager(eventsMgr)

	channelRegistry := channels.NewRegistry()
	if err := channelRegistry.Register(wechat.New()); err != nil {
		return fmt.Errorf("register wechat channel adapter: %w", err)
	}
	botRepo := bot.NewRepository(db)
	botService := bot.NewService(
		botRepo,
		channelRegistry,
		secretStore,
		chatService,
		sessionService,
		promptService,
		projectService,
		agents.BackendBuiltin,
		eventsMgr,
	)
	botService.SetWatchContextWrapper(func(ctx context.Context, onSession func(projectID uint, sessionID string)) context.Context {
		return platformtools.WithSessionWatchCallback(ctx, func(ev platformtools.SessionWatchEvent) {
			onSession(ev.ProjectID, ev.SessionID)
		})
	})
	chatService.SetToolPolicyResolver(botService.PolicyForChat)
	eventsMgr.RegisterHandler(events.ChannelBot, botService)
	botService.StartAll()
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		botService.Close(closeCtx)
	}()

	// Stop every live agent instance before the database is closed and the
	// data-directory lock released, so no `opencode acp`, `agy`, or `pi` child
	// process outlives the platform (finding 1). Defers unwind LIFO, so this
	// runs before closeDatabase and lock.Release.
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := instanceService.Close(closeCtx); err != nil {
			log.Printf("agent instance shutdown: %v", err)
		}
	}()

	// Transcript data management for the embedded agent: the settings center
	// lists and deletes the sessions its store owns, purging the platform
	// session index rows at the same time. A running turn refuses deletion.
	agentData := agentdata.NewService(db, agentdata.WithIndexPurger(
		func(nativeSessions []string) error {
			return sessionService.DeleteIndexByNative(agents.BackendBuiltin, nativeSessions)
		},
	), agentdata.WithActivityGate(quickSessionBusy(builtinAdapter)))

	handler := platformhttp.NewHTTPHandler(platformhttp.Dependencies{
		AgentData:   agentData,
		Auth:        authService,
		Projects:    projectService,
		Settings:    settingsService,
		Models:      modelConfig,
		Instances:   instanceService,
		AgentModels: agentModels,
		AgentUsage:  agentUsage,
		Sessions:    sessionService,
		Tasks:       taskService,
		Groups:      groupService,
		Prompts:     promptService,
		Roles:       rolesService,
		Terminal:    terminalService,
		Chats:       chatService,
		Events:      eventsService,
		Proxy:       proxyService,
		Bot:         botService,
		Memory:      memoryService,
		MCP:         mcpService,
		Knowledge:   knowledgeService,
		WebDir:      webDir,
	})

	// Listen explicitly so the log reports the concrete bound address (the
	// port is resolved when the configured port is 0) and startup fails
	// fast on a busy port with a clear error.
	addr := listenAddr
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	activeListenAddr.Update(listener.Addr().String())

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		// Bodies are small and bounded (maxRequestBodyBytes); a slow client
		// must not be able to hold a connection open indefinitely.
		ReadTimeout: 30 * time.Second,
		// Default cap for ordinary JSON API responses. Streaming SSE, file
		// transfers, and /proxy handlers MUST override this via
		// http.NewResponseController(w).SetWriteDeadline(...) per write or by
		// clearing the deadline for long-lived streams.
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), platform.New().Shutdown().Signals()...)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		errCh <- server.Serve(listener)
	}()
	log.Printf("platform listening on %s", listener.Addr())

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("server error: %w", err)
		}
	case <-ctx.Done():
		log.Printf("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("graceful shutdown failed: %w", err)
		}
		if err := registry.Close(shutdownCtx); err != nil {
			log.Printf("registry close: %v", err)
		}
	}
	return nil
}

func runMCPStdio(args []string) error {
	fs := flag.NewFlagSet(mcpStdioCommand, flag.ContinueOnError)
	dataDirFlag := fs.String("data-dir", "", "platform data directory")
	urlFlag := fs.String("url", "", "running platform Streamable HTTP MCP gateway URL to bridge over stdio")
	if err := fs.Parse(args); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), platform.New().Shutdown().Signals()...)
	defer stop()

	bridgeURL := strings.TrimSpace(*urlFlag)
	if bridgeURL == "" {
		bridgeURL = strings.TrimSpace(os.Getenv("PLATFORM_MCP_URL"))
	}
	if bridgeURL != "" {
		return coremcp.ServeHTTPStdioBridge(ctx, coremcp.HTTPBridgeOptions{
			URL:         bridgeURL,
			BearerToken: os.Getenv("PLATFORM_MCP_TOKEN"),
		}, os.Stdin, os.Stdout)
	}

	dataDir := resolveDataDir(*dataDirFlag)
	db, err := openDatabase(dataDir)
	if err != nil {
		return err
	}
	defer closeDatabase(db)

	secretStore, err := secrets.NewStore(dataDir)
	if err != nil {
		return err
	}
	projectService := projects.NewService(db)
	modelConfig := modelconfig.NewService(db, secretStore)
	memoryService := memory.NewService(db,
		memory.WithEmbeddingResolver(modelConfig),
		memory.WithLLMResolver(modelConfig),
		memory.WithProjectResolver(projectPathResolver{projects: projectService}),
	)
	defer memoryService.Close()

	mcpService := mcp.NewService(db, secretStore)
	defer mcpService.Close()
	mcpService.RegisterBuiltin(mcp.BuiltinRegistration{
		Slug:        memory.BuiltinProviderSlug,
		Name:        "记忆系统",
		Description: "平台内置全局与项目长期记忆服务",
		Provider:    memory.NewMCPProvider(memoryService),
		IsEnabled: func() bool {
			cfg, err := memoryService.GetPolicy()
			return err == nil && cfg.Enabled
		},
	})
	knowledgeService := knowledge.NewService(
		knowledge.NewRepository(db),
		dataDir,
		knowledge.WithProjectEnsurer(projectService),
		knowledge.WithOrganizerBackend(agents.BackendBuiltin),
	)
	if err := knowledgeService.Bootstrap(); err != nil {
		return fmt.Errorf("bootstrap knowledge base: %w", err)
	}
	mcpService.RegisterBuiltin(mcp.BuiltinRegistration{
		Slug:        knowledge.BuiltinMCPProviderSlug,
		Name:        "知识库",
		Description: "平台内置知识库收集箱写入服务（按指令将报告/结论保存为 Markdown）",
		Provider:    knowledge.NewMCPProvider(knowledgeService),
	})

	return mcpService.ServeStdio(ctx, os.Stdin, os.Stdout)
}
