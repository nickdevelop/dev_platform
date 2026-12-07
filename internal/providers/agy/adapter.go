package agy

import (
	"context"
	"sync"
	"time"

	"devplatform/internal/core/agents"
	"devplatform/internal/providers/acp"
)

// Compile-time proof of platform contract implementations.
var (
	_ agents.AgentAdapter         = (*Adapter)(nil)
	_ agents.HistoryReader        = (*Adapter)(nil)
	_ agents.PermissionReplier    = (*Adapter)(nil)
	_ agents.SessionTurnDetector  = (*Adapter)(nil)
	_ agents.SessionCommandLister = (*Adapter)(nil)
	_ agents.SessionPrewarmer     = (*Adapter)(nil)
	_ agents.UsageReporter        = (*Adapter)(nil)
	_ agents.BackendCloser        = (*Adapter)(nil)
	_ agents.MCPAutoInjector      = (*Adapter)(nil)
)

const (
	defaultStartTimeout  = 60 * time.Second
	pendingSessionPrefix = "pending-"
)

func isPendingSession(sessionID string) bool {
	return acp.IsPendingSession(sessionID)
}

// Options configures the agy adapter.
type Options struct {
	// Executable is the binary name or path. Defaults to "agy".
	Executable string
	// ResolveExecutable resolves the current binary path from settings.
	ResolveExecutable func() string
	// SelfExecutable overrides os.Executable() when building the stdio MCP bridge command.
	SelfExecutable string
	// PermissionMode provides the current tool permission mode ("confirm" or "auto").
	PermissionMode func() string
	// HistoryMode provides the configured history source ("agy" or "acp").
	HistoryMode func() string
	// DataDir is the platform data directory where AGENTS.md lives.
	DataDir string
	// WorkDir sets the working directory for the shared global ACP process.
	WorkDir string
	// SessionDir overrides the brain directory where transcript.jsonl lives.
	SessionDir string
	// Env overrides the child environment.
	Env []string
	// IdleTimeout configures how long an idle shared agy process stays running.
	IdleTimeout time.Duration
	// ResolveIdleTimeout optionally resolves IdleTimeout dynamically from settings.
	ResolveIdleTimeout func() time.Duration
	// StartTimeout bounds the wait for agy's init when the shared process starts.
	// Defaults to defaultStartTimeout.
	StartTimeout time.Duration
	// Now overrides the clock for deterministic testing.
	Now func() time.Time
	// NewID overrides UUID generation for testing.
	NewID func() (string, error)
	// ResolveMCPGateway resolves the platform's unified MCP gateway for session injection.
	ResolveMCPGateway func(ctx context.Context) (agents.MCPGatewayConfig, bool, error)
	// ListModelsOverride overrides ACP model probing for testing.
	ListModelsOverride func(ctx context.Context, directory string) ([]agents.ModelInfo, error)
	// GetUsageOverride overrides `agy -p /usage` execution for testing.
	GetUsageOverride func(ctx context.Context) (*agents.UsageReport, error)
}

// Adapter implements agents.AgentAdapter and agy-specific extensions on top of
// the shared ACP stdio base adapter.
type Adapter struct {
	*acp.Adapter

	executable        string
	resolveExecutable func() string
	historyMode       func() string
	dataDir           string
	sessionDir        string
	env               []string
	mu                sync.Mutex
	usageMu           sync.Mutex
	getUsageOverride  func(ctx context.Context) (*agents.UsageReport, error)
}

// New creates an agy adapter instance backed by the shared ACP adapter.
func New(options Options) *Adapter {
	exe := options.Executable
	if exe == "" {
		exe = "agy"
	}
	startTimeout := options.StartTimeout
	if startTimeout <= 0 {
		startTimeout = defaultStartTimeout
	}

	a := &Adapter{
		executable:        exe,
		resolveExecutable: options.ResolveExecutable,
		historyMode:       options.HistoryMode,
		dataDir:           options.DataDir,
		sessionDir:        options.SessionDir,
		env:               options.Env,
		getUsageOverride:  options.GetUsageOverride,
	}

	workDir := options.WorkDir
	if workDir == "" {
		workDir = options.DataDir
	}

	a.Adapter = acp.New(acp.Options{
		Backend:               agents.BackendAgy,
		Executable:            exe,
		ResolveExecutable:     a.execPath,
		SelfExecutable:        options.SelfExecutable,
		WorkDir:               workDir,
		DefaultPermissionMode: PermissionModeAuto,
		ResolvePermissionMode: options.PermissionMode,
		Env:                   options.Env,
		IdleTimeout:           options.IdleTimeout,
		ResolveIdleTimeout:    options.ResolveIdleTimeout,
		StartTimeout:          startTimeout,
		Now:                   options.Now,
		NewID:                 options.NewID,
		BuildArgs: func(acp.SessionLaunchSpec) []string {
			return buildChildArgs()
		},
		PrepareWorkspace: func(_ context.Context, directory string) error {
			_ = EnsureWorkspaceTrusted(directory)
			return nil
		},
		ResolveMCPGateway: options.ResolveMCPGateway,
		ResolveACPModeID: func(permissionMode string) string {
			switch permissionMode {
			case PermissionModeAuto:
				return "auto"
			case PermissionModeConfirm:
				// Respect the user's local agy permission preference for confirm mode.
				return "default"
			default:
				return ""
			}
		},
		ListModelsHook:  options.ListModelsOverride,
		EnableACPModels: true,
		CapabilitiesOverride: func(base agents.Capabilities) agents.Capabilities {
			base.ModelSelection = true
			base.SessionHistory = true
			return base
		},
	})

	return a
}

func (a *Adapter) execPath() string {
	if a.resolveExecutable != nil {
		if path := a.resolveExecutable(); path != "" {
			return path
		}
	}
	return resolveExecutable(a.executable)
}
