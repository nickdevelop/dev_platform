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
	_ agents.AgentAdapter        = (*Adapter)(nil)
	_ agents.HistoryReader       = (*Adapter)(nil)
	_ agents.PermissionReplier   = (*Adapter)(nil)
	_ agents.SessionTurnDetector = (*Adapter)(nil)
	_ agents.UsageReporter       = (*Adapter)(nil)
	_ agents.MCPConfigSyncer     = (*Adapter)(nil)
	_ agents.BackendCloser       = (*Adapter)(nil)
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
	// PermissionMode provides the current tool permission mode ("confirm" or "auto").
	PermissionMode func() string
	// DataDir is the platform data directory where AGENTS.md lives.
	DataDir string
	// SessionDir overrides the brain directory where transcript.jsonl lives.
	SessionDir string
	// Env overrides the child environment.
	Env []string
	// IdleTimeout configures how long an idle agy child stays running.
	IdleTimeout time.Duration
	// StartTimeout bounds the wait for agy's init when a child starts.
	// Defaults to defaultStartTimeout.
	StartTimeout time.Duration
	// Now overrides the clock for deterministic testing.
	Now func() time.Time
	// NewID overrides UUID generation for testing.
	NewID func() (string, error)
	// ListModelsOverride overrides `agy models` execution for testing.
	ListModelsOverride func(ctx context.Context, directory string) ([]agents.ModelInfo, error)
	// GetUsageOverride overrides `agy -p /usage` execution for testing.
	GetUsageOverride func(ctx context.Context) (*agents.UsageReport, error)
	// MCPCommandOverride overrides `agy mcp ...` CLI execution for testing.
	MCPCommandOverride func(ctx context.Context, args ...string) (string, error)
}

// Adapter implements agents.AgentAdapter and agy-specific extensions on top of
// the shared ACP stdio base adapter.
type Adapter struct {
	*acp.Adapter

	executable         string
	resolveExecutable  func() string
	dataDir            string
	sessionDir         string
	env                []string
	mu                 sync.Mutex
	usageMu            sync.Mutex
	listModelsOverride func(ctx context.Context, directory string) ([]agents.ModelInfo, error)
	getUsageOverride   func(ctx context.Context) (*agents.UsageReport, error)
	mcpCommandOverride func(ctx context.Context, args ...string) (string, error)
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
		executable:         exe,
		resolveExecutable:  options.ResolveExecutable,
		dataDir:            options.DataDir,
		sessionDir:         options.SessionDir,
		env:                options.Env,
		listModelsOverride: options.ListModelsOverride,
		getUsageOverride:   options.GetUsageOverride,
		mcpCommandOverride: options.MCPCommandOverride,
	}

	a.Adapter = acp.New(acp.Options{
		Backend:               agents.BackendAgy,
		Executable:            exe,
		ResolveExecutable:     a.execPath,
		DefaultPermissionMode: PermissionModeAuto,
		ResolvePermissionMode: options.PermissionMode,
		Env:                   options.Env,
		IdleTimeout:           options.IdleTimeout,
		StartTimeout:          startTimeout,
		Now:                   options.Now,
		NewID:                 options.NewID,
		BuildArgs: func(spec acp.SessionLaunchSpec) []string {
			return buildChildArgs(spec.PermissionMode, spec.Directory)
		},
		PrepareWorkspace: func(_ context.Context, directory string) error {
			_ = EnsureWorkspaceTrusted(directory)
			return nil
		},
		ResolveACPModeID: func(permissionMode string) string {
			if permissionMode == PermissionModeAuto {
				return "auto"
			}
			return ""
		},
		ListModelsHook: a.listModels,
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
