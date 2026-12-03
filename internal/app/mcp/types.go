package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"devplatform/internal/core/agents"
	coremcp "devplatform/internal/core/mcp"
)

// Server kinds and connection statuses.
const (
	KindBuiltin  = "internal"
	KindExternal = "external"

	StatusConnected    = "connected"
	StatusDisconnected = "disconnected"
	StatusDisabled     = "disabled"
	StatusError        = "error"
)

// GatewayServerName is the entry name written into external agent configs.
const GatewayServerName = "dev_platform"

// Service errors mapped to HTTP statuses by handlers.
var (
	ErrServerNotFound = errors.New("mcp: server not found")
	ErrInvalidServer  = errors.New("mcp: invalid server configuration")
	ErrServerConflict = errors.New("mcp: server slug already exists")
	ErrUnsupported    = errors.New("mcp: backend does not support MCP configuration")
)

// SecretStore abstracts the platform secret store for credentials and gateway tokens.
type SecretStore interface {
	Set(ctx context.Context, id, value string) error
	Get(ctx context.Context, id string) (string, error)
	Delete(ctx context.Context, id string) error
}

// ToolSummary describes one discovered tool exposed by a built-in or external MCP server.
type ToolSummary struct {
	Name        string          `json:"name"`
	RawName     string          `json:"rawName"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
	ReadOnly    bool            `json:"readOnly"`
	ServerSlug  string          `json:"serverSlug"`
	Kind        string          `json:"kind"`
}

// ServerDTO is the JSON-stable API representation of one MCP capability/server.
type ServerDTO struct {
	ID               uint          `json:"id"`
	Kind             string        `json:"kind"`
	Slug             string        `json:"slug"`
	Name             string        `json:"name"`
	Description      string        `json:"description"`
	Transport        string        `json:"transport"`
	Enabled          bool          `json:"enabled"`
	Command          string        `json:"command,omitempty"`
	Args             []string      `json:"args,omitempty"`
	Cwd              string        `json:"cwd,omitempty"`
	URL              string        `json:"url,omitempty"`
	TimeoutSeconds   int           `json:"timeoutSeconds,omitempty"`
	EnvKeys          []string      `json:"envKeys,omitempty"`
	HeaderKeys       []string      `json:"headerKeys,omitempty"`
	HasEnvSecrets    bool          `json:"hasEnvSecrets"`
	HasHeaderSecrets bool          `json:"hasHeaderSecrets"`
	Status           string        `json:"status"`
	LastError        string        `json:"lastError,omitempty"`
	Tools            []ToolSummary `json:"tools"`
	ToolCount        int           `json:"toolCount"`
	CreatedAt        *time.Time    `json:"createdAt,omitempty"`
	UpdatedAt        *time.Time    `json:"updatedAt,omitempty"`
}

// ServerInput creates, updates, or tests an external MCP server.
type ServerInput struct {
	ServerID       uint              `json:"serverId,omitempty"`
	Slug           string            `json:"slug"`
	Name           string            `json:"name"`
	Description    string            `json:"description"`
	Transport      string            `json:"transport"`
	Enabled        *bool             `json:"enabled"`
	Command        string            `json:"command"`
	Args           []string          `json:"args"`
	Cwd            string            `json:"cwd"`
	URL            string            `json:"url"`
	TimeoutSeconds int               `json:"timeoutSeconds"`
	Env            map[string]string `json:"env"`
	Headers        map[string]string `json:"headers"`
}

// GatewaySettings persists the platform's unified MCP gateway settings.
type GatewaySettings struct {
	Enabled        bool   `json:"enabled"`
	AutoSyncAgents bool   `json:"autoSyncAgents"`
	TokenSecretRef string `json:"-"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
}

// AgentSyncItem reports one backend's MCP compatibility and sync state.
type AgentSyncItem struct {
	Backend     string               `json:"backend"`
	Label       string               `json:"label"`
	SupportsMCP bool                 `json:"supportsMcp"`
	Status      agents.MCPSyncStatus `json:"status"`
}

// OverviewDTO consolidates gateway configuration, servers, and external agent sync states.
type OverviewDTO struct {
	GatewayEnabled     bool            `json:"gatewayEnabled"`
	AutoSyncAgents     bool            `json:"autoSyncAgents"`
	GatewayURL         string          `json:"gatewayUrl"`
	TokenMasked        string          `json:"tokenMasked"`
	StdioBridgeCommand string          `json:"stdioBridgeCommand"`
	Servers            []ServerDTO     `json:"servers"`
	Agents             []AgentSyncItem `json:"agents"`
}

// ExecutableTool is an OpenAI-compatible tool definition ready for builtin/chat loops.
type ExecutableTool struct {
	Name        string
	Description string
	Parameters  json.RawMessage
	ReadOnly    bool
	ServerSlug  string
	Kind        string
}

// BuiltinRegistration registers an internal MCP provider into the hub.
type BuiltinRegistration struct {
	Slug        string
	Name        string
	Description string
	Provider    coremcp.ToolProvider
	IsEnabled   func() bool
}
