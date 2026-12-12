package opencode

import (
	"context"
	"strings"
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
	_ agents.BackendCloser        = (*Adapter)(nil)
	_ agents.MCPAutoInjector      = (*Adapter)(nil)
)

const defaultStartTimeout = 60 * time.Second

// Options configures the opencode adapter backed by `opencode acp`.
type Options struct {
	// Executable is the opencode binary name or path. Defaults to "opencode".
	Executable string
	// ResolveExecutable resolves the current binary path from settings.
	ResolveExecutable func() string
	// SelfExecutable overrides os.Executable() when building the stdio MCP bridge command.
	SelfExecutable string
	// PermissionMode provides the current tool permission mode ("confirm" or "auto").
	PermissionMode func() string
	// DataDir is the platform data directory where global configuration lives.
	DataDir string
	// WorkDir sets the working directory for the shared global ACP process.
	WorkDir string
	// Env overrides the child environment.
	Env []string
	// IdleTimeout configures how long an idle shared opencode ACP process stays running.
	IdleTimeout time.Duration
	// ResolveIdleTimeout optionally resolves IdleTimeout dynamically from settings.
	ResolveIdleTimeout func() time.Duration
	// StartTimeout bounds the wait for opencode's ACP init when the shared process starts.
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
}

// Adapter implements agents.AgentAdapter and OpenCode extensions on top of the
// shared ACP stdio base adapter (`opencode acp`).
type Adapter struct {
	*acp.Adapter

	executable        string
	resolveExecutable func() string
}

// New creates an opencode adapter instance backed by the shared ACP adapter.
func New(options Options) *Adapter {
	exe := strings.TrimSpace(options.Executable)
	if exe == "" {
		exe = "opencode"
	}
	startTimeout := options.StartTimeout
	if startTimeout <= 0 {
		startTimeout = defaultStartTimeout
	}

	a := &Adapter{
		executable:        exe,
		resolveExecutable: options.ResolveExecutable,
	}

	workDir := strings.TrimSpace(options.WorkDir)
	if workDir == "" {
		workDir = strings.TrimSpace(options.DataDir)
	}

	a.Adapter = acp.New(acp.Options{
		Backend:               agents.BackendOpenCodeV2,
		Executable:            exe,
		ResolveExecutable:     a.resolvedExecPath,
		SelfExecutable:        options.SelfExecutable,
		WorkDir:               workDir,
		DefaultPermissionMode: acp.PermissionModeConfirm,
		ResolvePermissionMode: options.PermissionMode,
		Env:                   options.Env,
		IdleTimeout:           options.IdleTimeout,
		ResolveIdleTimeout:    options.ResolveIdleTimeout,
		StartTimeout:          startTimeout,
		Now:                   options.Now,
		NewID:                 options.NewID,
		BuildArgs: func(acp.SessionLaunchSpec) []string {
			return []string{"acp"}
		},
		ResolveMCPGateway: options.ResolveMCPGateway,
		ListModelsHook:    options.ListModelsOverride,
		InferModelProvider: func(_ agents.BackendID, modelID string) string {
			if strings.Contains(strings.ToLower(modelID), "deepseek") {
				return "deepseek"
			}
			return ""
		},
		EnableACPModels:   true,
		CapabilitiesOverride: func(base agents.Capabilities) agents.Capabilities {
			base.ModelSelection = true
			base.SessionHistory = true
			return base
		},
	})

	return a
}

// execPath returns the configured executable name or path without PATH probing.
func (a *Adapter) execPath() string {
	if a.resolveExecutable != nil {
		if path := strings.TrimSpace(a.resolveExecutable()); path != "" {
			return path
		}
	}
	return a.executable
}

func (a *Adapter) resolvedExecPath() string {
	if resolved, err := a.probePath(); err == nil && strings.TrimSpace(resolved) != "" {
		return resolved
	}
	return a.execPath()
}
