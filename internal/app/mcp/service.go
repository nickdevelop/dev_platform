package mcp

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"

	"gorm.io/gorm"

	"devplatform/internal/app/database"
	"devplatform/internal/app/secrets"
	"devplatform/internal/core/agents"
	coremcp "devplatform/internal/core/mcp"
)

const (
	maxToolOutputRunes  = 32000
	gatewayTokenRefID   = "mcp_gateway_bearer_token"
	defaultGatewayProto = "http"
)

var (
	slugPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	reservedSlugs    = map[string]bool{"memory": true, "knowledge": true}
	toolNameCleaner  = regexp.MustCompile(`[^A-Za-z0-9_]+`)
	toolAliasPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
)

type managedClient struct {
	client    *coremcp.Client
	status    string
	lastError string
	tools     []coremcp.Tool
}

// Service manages built-in and external MCP servers, exposes a unified MCP
// gateway, adapts tools for in-process agents/assistants, and synchronizes
// external agent CLI configurations.
type Service struct {
	repo         *Repository
	secrets      SecretStore
	catalog      *agents.Catalog
	registry     *agents.Registry
	listenAddrFn func() string

	mu       sync.RWMutex
	builtins map[string]BuiltinRegistration
	order    []string
	clients  map[uint]*managedClient
	connLock sync.Mutex
	connMus  map[uint]*sync.Mutex
	tokenMu       sync.Mutex
	fallbackToken string
}

// Option customizes mcp.Service.
type Option func(*Service)

// WithCatalogAndRegistry wires the agent catalog and registry for external sync.
func WithCatalogAndRegistry(catalog *agents.Catalog, registry *agents.Registry) Option {
	return func(s *Service) {
		s.catalog = catalog
		s.registry = registry
	}
}

// WithListenAddrResolver supplies the platform HTTP listen address used to derive
// local gateway URLs (e.g. ":8080" -> "http://127.0.0.1:8080/mcp").
func WithListenAddrResolver(fn func() string) Option {
	return func(s *Service) { s.listenAddrFn = fn }
}

// NewService creates a new MCP hub service.
func NewService(db *gorm.DB, secretStore SecretStore, opts ...Option) *Service {
	s := &Service{
		repo:     NewRepository(db, secretStore),
		secrets:  secretStore,
		builtins: make(map[string]BuiltinRegistration),
		clients:  make(map[uint]*managedClient),
		connMus:  make(map[uint]*sync.Mutex),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// RegisterBuiltin registers a built-in MCP capability provider (e.g. "memory").
func (s *Service) RegisterBuiltin(reg BuiltinRegistration) {
	if strings.TrimSpace(reg.Slug) == "" || reg.Provider == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.builtins[reg.Slug]; !exists {
		s.order = append(s.order, reg.Slug)
	}
	s.builtins[reg.Slug] = reg
}

// Close terminates all active external MCP client connections cleanly.
func (s *Service) Close() {
	s.mu.Lock()
	clients := make([]*coremcp.Client, 0, len(s.clients))
	for _, mc := range s.clients {
		if mc != nil && mc.client != nil {
			clients = append(clients, mc.client)
		}
	}
	s.clients = make(map[uint]*managedClient)
	s.mu.Unlock()

	for _, c := range clients {
		_ = c.Close()
	}
}

// GatewayURL returns the local loopback Streamable HTTP URL for the unified MCP gateway.
func (s *Service) GatewayURL() string {
	addr := ":8080"
	if s.listenAddrFn != nil {
		if v := strings.TrimSpace(s.listenAddrFn()); v != "" {
			addr = v
		}
	}
	host := "127.0.0.1"
	port := "8080"
	if strings.HasPrefix(addr, ":") {
		port = strings.TrimPrefix(addr, ":")
	} else if idx := strings.LastIndex(addr, ":"); idx >= 0 {
		h := strings.TrimSpace(addr[:idx])
		p := strings.TrimSpace(addr[idx+1:])
		if h != "" && h != "0.0.0.0" && h != "::" && h != "[::]" {
			host = h
		}
		if p != "" {
			port = p
		}
	}
	return fmt.Sprintf("%s://%s:%s/mcp", defaultGatewayProto, host, port)
}

// GatewayConfig returns the active unified MCP gateway connection details when enabled.
func (s *Service) GatewayConfig(ctx context.Context) (agents.MCPGatewayConfig, bool, error) {
	cfg, err := s.repo.GetGatewaySettings()
	if err != nil {
		return agents.MCPGatewayConfig{}, false, err
	}
	if !cfg.Enabled {
		return agents.MCPGatewayConfig{}, false, nil
	}
	token, err := s.EnsureGatewayToken(ctx)
	if err != nil {
		return agents.MCPGatewayConfig{}, false, err
	}
	return agents.MCPGatewayConfig{
		ServerName:  GatewayServerName,
		URL:         s.GatewayURL(),
		BearerToken: token,
	}, true, nil
}

// EnsureGatewayToken returns the persisted bearer token, creating one lazily on first access.
func (s *Service) EnsureGatewayToken(ctx context.Context) (string, error) {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()

	settings, err := s.repo.GetGatewaySettings()
	if err != nil {
		return "", err
	}
	ref := settings.TokenSecretRef
	if ref == "" {
		ref = gatewayTokenRefID
	}
	if s.secrets != nil {
		if existing, err := s.secrets.Get(ctx, ref); err == nil && strings.TrimSpace(existing) != "" {
			if settings.TokenSecretRef == "" {
				settings.TokenSecretRef = ref
				_, _ = s.repo.SaveGatewaySettings(settings)
			}
			return existing, nil
		}
	} else if s.fallbackToken != "" {
		return s.fallbackToken, nil
	}
	return s.rotateTokenLocked(ctx, settings, ref)
}

// RotateGatewayToken generates a new random Bearer token for the unified MCP gateway.
func (s *Service) RotateGatewayToken(ctx context.Context) (string, error) {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()

	settings, err := s.repo.GetGatewaySettings()
	if err != nil {
		return "", err
	}
	ref := settings.TokenSecretRef
	if ref == "" {
		ref = gatewayTokenRefID
	}
	token, err := s.rotateTokenLocked(ctx, settings, ref)
	if err != nil {
		return "", err
	}
	if settings.AutoSyncAgents {
		_, _ = s.SyncAllEnabledAgents(ctx)
	}
	return token, nil
}

func (s *Service) rotateTokenLocked(ctx context.Context, settings GatewaySettings, ref string) (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token := "dpmcp_" + hex.EncodeToString(raw[:])
	if s.secrets != nil {
		if err := s.secrets.Set(ctx, ref, token); err != nil {
			return "", err
		}
	} else {
		s.fallbackToken = token
	}
	if settings.TokenSecretRef != ref {
		settings.TokenSecretRef = ref
		if _, err := s.repo.SaveGatewaySettings(settings); err != nil {
			return "", err
		}
	}
	return token, nil
}

// UpdateGatewaySettings updates gateway enablement and auto-sync preferences.
func (s *Service) UpdateGatewaySettings(ctx context.Context, enabled, autoSync bool) (GatewaySettings, error) {
	cfg, err := s.repo.GetGatewaySettings()
	if err != nil {
		return GatewaySettings{}, err
	}
	cfg.Enabled = enabled
	cfg.AutoSyncAgents = autoSync
	saved, err := s.repo.SaveGatewaySettings(cfg)
	if err != nil {
		return GatewaySettings{}, err
	}
	if autoSync && enabled {
		_, _ = s.SyncAllEnabledAgents(ctx)
	}
	return saved, nil
}

// Overview returns the complete MCP hub summary (gateway, servers, and agent sync statuses).
func (s *Service) Overview(ctx context.Context) (OverviewDTO, error) {
	cfg, err := s.repo.GetGatewaySettings()
	if err != nil {
		return OverviewDTO{}, err
	}
	token, _ := s.EnsureGatewayToken(ctx)
	servers, err := s.ListServers(ctx)
	if err != nil {
		return OverviewDTO{}, err
	}
	agentItems := s.ListAgentSyncStatuses(ctx)

	return OverviewDTO{
		GatewayEnabled:     cfg.Enabled,
		AutoSyncAgents:     cfg.AutoSyncAgents,
		GatewayURL:         s.GatewayURL(),
		TokenMasked:        maskToken(token),
		StdioBridgeCommand: "platform mcp-stdio",
		Servers:            servers,
		Agents:             agentItems,
	}, nil
}

// ListServers returns all built-in capabilities and configured external MCP servers.
func (s *Service) ListServers(ctx context.Context) ([]ServerDTO, error) {
	cfgMap := s.loadAllToolConfigMap()

	s.mu.RLock()
	builtins := make([]BuiltinRegistration, 0, len(s.order))
	for _, slug := range s.order {
		builtins = append(builtins, s.builtins[slug])
	}
	s.mu.RUnlock()

	out := make([]ServerDTO, 0, len(builtins)+8)
	for _, b := range builtins {
		out = append(out, s.builtinDTO(ctx, b, cfgMap[b.Slug]))
	}

	rows, err := s.repo.ListServers()
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out = append(out, s.externalDTOWithConfigs(ctx, row, cfgMap[row.Slug]))
	}
	return out, nil
}

// CreateServer adds a new external MCP server and optionally connects/discovers its tools.
func (s *Service) CreateServer(ctx context.Context, input ServerInput) (ServerDTO, error) {
	row, envMap, headersMap, err := s.validateExternalInput(input, nil)
	if err != nil {
		return ServerDTO{}, err
	}
	if _, exists, err := s.repo.GetServerBySlug(row.Slug); err != nil {
		return ServerDTO{}, err
	} else if exists {
		return ServerDTO{}, ErrServerConflict
	}

	row.EnvSecretRef, err = s.repo.saveSecretMap(ctx, "", envMap)
	if err != nil {
		return ServerDTO{}, err
	}
	row.HeadersSecretRef, err = s.repo.saveSecretMap(ctx, "", headersMap)
	if err != nil {
		return ServerDTO{}, err
	}

	if err := s.repo.CreateServer(&row); err != nil {
		s.repo.deleteSecret(ctx, row.EnvSecretRef)
		s.repo.deleteSecret(ctx, row.HeadersSecretRef)
		return ServerDTO{}, err
	}

	if row.Enabled {
		_, _ = s.ReconnectServer(ctx, row.ID)
	}
	return s.externalDTO(ctx, row), nil
}

// UpdateServer modifies an existing external MCP server and refreshes its connection.
func (s *Service) UpdateServer(ctx context.Context, id uint, input ServerInput) (ServerDTO, error) {
	existing, err := s.repo.GetServer(id)
	if err != nil {
		return ServerDTO{}, err
	}
	row, envMap, headersMap, err := s.validateExternalInput(input, &existing)
	if err != nil {
		return ServerDTO{}, err
	}
	if row.Slug != existing.Slug {
		if other, exists, err := s.repo.GetServerBySlug(row.Slug); err != nil {
			return ServerDTO{}, err
		} else if exists && other.ID != existing.ID {
			return ServerDTO{}, ErrServerConflict
		}
	}

	if input.Env != nil {
		row.EnvSecretRef, err = s.repo.saveSecretMap(ctx, existing.EnvSecretRef, envMap)
		if err != nil {
			return ServerDTO{}, err
		}
	} else {
		row.EnvSecretRef = existing.EnvSecretRef
	}
	if input.Headers != nil {
		row.HeadersSecretRef, err = s.repo.saveSecretMap(ctx, existing.HeadersSecretRef, headersMap)
		if err != nil {
			return ServerDTO{}, err
		}
	} else {
		row.HeadersSecretRef = existing.HeadersSecretRef
	}

	if err := s.repo.UpdateServer(&row); err != nil {
		return ServerDTO{}, err
	}
	if row.Slug != existing.Slug {
		_ = s.repo.RenameToolConfigServerSlug(existing.Slug, row.Slug)
	}
	s.disconnectServer(row.ID)
	if row.Enabled {
		_, _ = s.ReconnectServer(ctx, row.ID)
	}
	return s.externalDTO(ctx, row), nil
}

// DeleteServer disconnects and removes an external MCP server and its stored credentials.
func (s *Service) DeleteServer(ctx context.Context, id uint) error {
	row, err := s.repo.GetServer(id)
	if err != nil {
		return err
	}
	s.disconnectServer(id)
	if err := s.repo.DeleteServer(id); err != nil {
		return err
	}
	_ = s.repo.DeleteToolConfigsByServer(row.Slug)
	s.repo.deleteSecret(ctx, row.EnvSecretRef)
	s.repo.deleteSecret(ctx, row.HeadersSecretRef)
	return nil
}

// TestServer validates a candidate MCP server config transiently without saving it.
// When ServerID is provided, stored env/header secrets are loaded and merged with any overrides.
func (s *Service) TestServer(ctx context.Context, input ServerInput) ([]ToolSummary, error) {
	var existing *database.MCPServer
	if input.ServerID > 0 {
		found, err := s.repo.GetServer(input.ServerID)
		if err != nil {
			return nil, err
		}
		existing = &found
	}
	row, envMap, headersMap, err := s.validateExternalInput(input, existing)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		envMap = mergeSecretMaps(s.repo.loadSecretMap(ctx, existing.EnvSecretRef), envMap)
		headersMap = mergeSecretMaps(s.repo.loadSecretMap(ctx, existing.HeadersSecretRef), headersMap)
	}
	spec := buildSpec(row, envMap, headersMap)
	client, err := coremcp.Connect(ctx, spec)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	tools, err := client.ListTools(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ToolSummary, 0, len(tools))
	for _, t := range tools {
		out = append(out, toToolSummary(row.Slug, row.Name, KindExternal, t, nil))
	}
	return out, nil
}

func mergeSecretMaps(stored, overrides map[string]string) map[string]string {
	if len(stored) == 0 && len(overrides) == 0 {
		return nil
	}
	merged := make(map[string]string, len(stored)+len(overrides))
	for k, v := range stored {
		merged[k] = v
	}
	for k, v := range overrides {
		merged[k] = v
	}
	return merged
}

// ReconnectServer closes any stale client for id, connects fresh, and caches its tools.
func (s *Service) ReconnectServer(ctx context.Context, id uint) (ServerDTO, error) {
	row, err := s.repo.GetServer(id)
	if err != nil {
		return ServerDTO{}, err
	}
	s.disconnectServer(id)
	if !row.Enabled {
		return s.externalDTO(ctx, row), nil
	}

	envMap := s.repo.loadSecretMap(ctx, row.EnvSecretRef)
	headersMap := s.repo.loadSecretMap(ctx, row.HeadersSecretRef)
	spec := buildSpec(row, envMap, headersMap)
	client, connErr := coremcp.Connect(ctx, spec)
	if connErr != nil {
		mc := &managedClient{
			status:    StatusError,
			lastError: redactSecrets(connErr.Error(), envMap, headersMap),
		}
		s.mu.Lock()
		s.clients[id] = mc
		s.mu.Unlock()
		return s.externalDTO(ctx, row), connErr
	}

	tools, listErr := client.ListTools(ctx)
	if listErr != nil {
		_ = client.Close()
		mc := &managedClient{
			status:    StatusError,
			lastError: redactSecrets(listErr.Error(), envMap, headersMap),
		}
		s.mu.Lock()
		s.clients[id] = mc
		s.mu.Unlock()
		return s.externalDTO(ctx, row), listErr
	}

	s.mu.Lock()
	s.clients[id] = &managedClient{
		client: client,
		status: StatusConnected,
		tools:  tools,
	}
	s.mu.Unlock()
	return s.externalDTO(ctx, row), nil
}

// ListExecutableTools returns OpenAI-ready tools for in-process agents/assistants.
// When includeAll is true, every enabled built-in and external MCP server is included.
func (s *Service) ListExecutableTools(ctx context.Context, allowedSlugs []string, includeAll bool) []ExecutableTool {
	cfg, _ := s.repo.GetGatewaySettings()
	if !cfg.Enabled {
		return nil
	}

	allowed := make(map[string]bool, len(allowedSlugs))
	for _, slug := range allowedSlugs {
		if trimmed := strings.TrimSpace(slug); trimmed != "" {
			allowed[trimmed] = true
		}
	}
	cfgMap := s.loadAllToolConfigMap()

	s.mu.RLock()
	builtins := make([]BuiltinRegistration, 0, len(s.order))
	for _, slug := range s.order {
		builtins = append(builtins, s.builtins[slug])
	}
	s.mu.RUnlock()

	var out []ExecutableTool
	for _, b := range builtins {
		if !includeAll && !allowed[b.Slug] {
			continue
		}
		if b.IsEnabled != nil && !b.IsEnabled() {
			continue
		}
		if b.Provider == nil {
			continue
		}
		tools, err := b.Provider.ListTools(ctx)
		if err != nil {
			continue
		}
		serverCfgs := cfgMap[b.Slug]
		for _, t := range tools {
			var tc *database.MCPToolConfig
			if serverCfgs != nil {
				if found, ok := serverCfgs[t.Name]; ok {
					tc = &found
				}
			}
			exposedName, effectiveDesc, _, enabled := effectiveToolPresentation(b.Slug, b.Name, KindBuiltin, t, tc)
			if !enabled {
				continue
			}
			out = append(out, ExecutableTool{
				Name:        exposedName,
				Description: effectiveDesc,
				Parameters:  t.InputSchema,
				ReadOnly:    t.Annotations != nil && t.Annotations.ReadOnlyHint != nil && *t.Annotations.ReadOnlyHint,
				ServerSlug:  b.Slug,
				Kind:        KindBuiltin,
			})
		}
	}

	rows, err := s.repo.ListServers()
	if err != nil {
		return out
	}
	for _, row := range rows {
		if !row.Enabled {
			continue
		}
		if !includeAll && !allowed[row.Slug] {
			continue
		}
		tools := s.ensureExternalTools(ctx, row)
		serverCfgs := cfgMap[row.Slug]
		for _, t := range tools {
			var tc *database.MCPToolConfig
			if serverCfgs != nil {
				if found, ok := serverCfgs[t.Name]; ok {
					tc = &found
				}
			}
			exposedName, effectiveDesc, _, enabled := effectiveToolPresentation(row.Slug, row.Name, KindExternal, t, tc)
			if !enabled {
				continue
			}
			out = append(out, ExecutableTool{
				Name:        exposedName,
				Description: effectiveDesc,
				Parameters:  t.InputSchema,
				ReadOnly:    t.Annotations != nil && t.Annotations.ReadOnlyHint != nil && *t.Annotations.ReadOnlyHint,
				ServerSlug:  row.Slug,
				Kind:        KindExternal,
			})
		}
	}
	return out
}

// ExecuteTool dispatches a tool call to the matching built-in provider or external MCP client.
func (s *Service) ExecuteTool(ctx context.Context, name string, argsJSON string, meta coremcp.ExecutionMeta) (string, bool, error) {
	cfg, _ := s.repo.GetGatewaySettings()
	if !cfg.Enabled {
		return "", false, fmt.Errorf("mcp: gateway is disabled")
	}

	rawArgs := json.RawMessage(strings.TrimSpace(argsJSON))
	if len(rawArgs) == 0 {
		rawArgs = json.RawMessage(`{}`)
	}

	cfgMap := s.loadAllToolConfigMap()

	// Check built-in providers first (matching exposed name: alias or raw name).
	s.mu.RLock()
	builtins := make([]BuiltinRegistration, 0, len(s.order))
	for _, slug := range s.order {
		builtins = append(builtins, s.builtins[slug])
	}
	s.mu.RUnlock()

	for _, b := range builtins {
		if b.IsEnabled != nil && !b.IsEnabled() {
			continue
		}
		if b.Provider == nil {
			continue
		}
		tools, err := b.Provider.ListTools(ctx)
		if err != nil {
			continue
		}
		serverCfgs := cfgMap[b.Slug]
		for _, t := range tools {
			var tc *database.MCPToolConfig
			if serverCfgs != nil {
				if found, ok := serverCfgs[t.Name]; ok {
					tc = &found
				}
			}
			exposedName, _, _, enabled := effectiveToolPresentation(b.Slug, b.Name, KindBuiltin, t, tc)
			if exposedName != name {
				continue
			}
			if !enabled {
				return "", false, fmt.Errorf("mcp: tool %q is disabled", name)
			}
			res, callErr := b.Provider.CallTool(ctx, t.Name, rawArgs, meta)
			if callErr != nil {
				return "", false, callErr
			}
			txt := truncateOutput(res.ExtractText())
			if res.IsError {
				return txt, false, fmt.Errorf("%s", txt)
			}
			return txt, false, nil
		}
	}

	// Resolve external server & original raw tool name (either via configured alias or <slug>__<rawName>).
	slug, rawName, aliasedCfg, resolvedByAlias := resolveExternalTargetByName(name, cfgMap)
	if !resolvedByAlias {
		parts := strings.SplitN(name, "__", 2)
		if len(parts) != 2 {
			return "", true, fmt.Errorf("mcp: tool %q not found", name)
		}
		slug, rawName = parts[0], parts[1]
	}

	row, ok, err := s.repo.GetServerBySlug(slug)
	if err != nil || !ok || !row.Enabled {
		return "", true, fmt.Errorf("mcp: server %q unavailable", slug)
	}

	if aliasedCfg != nil && !aliasedCfg.Enabled {
		return "", true, fmt.Errorf("mcp: tool %q is disabled", name)
	}

	client, envMap, headersMap, err := s.ensureExternalClient(ctx, row)
	if err != nil {
		return "", true, err
	}

	actualName := rawName
	if !resolvedByAlias {
		actualName = s.resolveOriginalToolName(row.ID, rawName)
		if serverCfgs := cfgMap[row.Slug]; serverCfgs != nil {
			if tc, exists := serverCfgs[actualName]; exists {
				if strings.TrimSpace(tc.Alias) != "" && strings.TrimSpace(tc.Alias) != name {
					return "", true, fmt.Errorf("mcp: tool %q not found", name)
				}
				if !tc.Enabled {
					return "", true, fmt.Errorf("mcp: tool %q is disabled", name)
				}
			}
		}
	}

	res, err := client.CallTool(ctx, actualName, rawArgs)
	if err != nil {
		// Retry once on dropped connection.
		s.disconnectServer(row.ID)
		client2, _, _, err2 := s.ensureExternalClient(ctx, row)
		if err2 != nil {
			return "", true, fmt.Errorf("%s", redactSecrets(err.Error(), envMap, headersMap))
		}
		res, err = client2.CallTool(ctx, actualName, rawArgs)
		if err != nil {
			return "", true, fmt.Errorf("%s", redactSecrets(err.Error(), envMap, headersMap))
		}
	}
	txt := truncateOutput(redactSecrets(res.ExtractText(), envMap, headersMap))
	if res.IsError {
		return txt, true, fmt.Errorf("%s", txt)
	}
	return txt, true, nil
}

// UpdateToolConfig updates per-tool enablement, alias, and description for a built-in or external MCP server.
func (s *Service) UpdateToolConfig(ctx context.Context, serverSlug string, input ToolConfigInput) (ServerDTO, error) {
	slug := strings.ToLower(strings.TrimSpace(serverSlug))
	rawName := strings.TrimSpace(input.RawName)
	if slug == "" || rawName == "" {
		return ServerDTO{}, fmt.Errorf("%w: serverSlug and rawName are required", ErrInvalidTool)
	}

	// Verify server exists (either built-in or external).
	s.mu.RLock()
	builtin, isBuiltin := s.builtins[slug]
	s.mu.RUnlock()

	var extRow database.MCPServer
	if !isBuiltin {
		found, ok, err := s.repo.GetServerBySlug(slug)
		if err != nil {
			return ServerDTO{}, err
		}
		if !ok {
			return ServerDTO{}, ErrServerNotFound
		}
		extRow = found
	}

	existing, exists, err := s.repo.GetToolConfig(slug, rawName)
	if err != nil {
		return ServerDTO{}, err
	}
	if !exists {
		existing = database.MCPToolConfig{
			ServerSlug: slug,
			RawName:    rawName,
			Enabled:    true,
		}
	}

	if input.Enabled != nil {
		existing.Enabled = *input.Enabled
	}
	if input.Alias != nil {
		alias := strings.TrimSpace(*input.Alias)
		if alias != "" {
			if !toolAliasPattern.MatchString(alias) {
				return ServerDTO{}, fmt.Errorf("%w: alias must match [A-Za-z0-9][A-Za-z0-9_-]{0,63}", ErrInvalidTool)
			}
			if err := s.checkToolAliasConflict(ctx, slug, rawName, alias); err != nil {
				return ServerDTO{}, err
			}
		}
		existing.Alias = alias
	}
	if input.Description != nil {
		existing.Description = strings.TrimSpace(*input.Description)
	}

	if err := s.repo.UpsertToolConfig(&existing); err != nil {
		return ServerDTO{}, err
	}

	if isBuiltin {
		cfgs := s.loadServerToolConfigMap(slug)
		return s.builtinDTO(ctx, builtin, cfgs), nil
	}
	return s.externalDTO(ctx, extRow), nil
}

// GatewayProvider exposes the aggregated enabled tools as a coremcp.ToolProvider
// for the external Streamable HTTP / stdio unified gateway.
func (s *Service) GatewayProvider() coremcp.ToolProvider {
	return &gatewayToolProvider{svc: s}
}

// GatewayHandler returns the Streamable HTTP handler secured by Bearer Token auth.
func (s *Service) GatewayHandler() http.Handler {
	srv := coremcp.NewServer(coremcp.ServerOptions{
		Name:         GatewayServerName,
		Version:      "1.0.0",
		Instructions: "dev_platform unified MCP gateway exposing built-in memory and configured external MCP tools.",
		Provider:     s.GatewayProvider(),
	})
	return srv.HTTPHandler(coremcp.HTTPOptions{
		Source: "external_mcp",
		Authorize: func(r *http.Request) bool {
			cfg, err := s.repo.GetGatewaySettings()
			if err != nil || !cfg.Enabled {
				return false
			}
			authz := strings.TrimSpace(r.Header.Get("Authorization"))
			const prefix = "Bearer "
			if !strings.HasPrefix(authz, prefix) {
				return false
			}
			presented := strings.TrimSpace(strings.TrimPrefix(authz, prefix))
			expected, err := s.EnsureGatewayToken(r.Context())
			if err != nil || expected == "" {
				return false
			}
			return subtle.ConstantTimeCompare([]byte(presented), []byte(expected)) == 1
		},
	})
}

// ServeStdio runs the unified MCP gateway over stdio (for `platform mcp-stdio`).
func (s *Service) ServeStdio(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	srv := coremcp.NewServer(coremcp.ServerOptions{
		Name:         GatewayServerName,
		Version:      "1.0.0",
		Instructions: "dev_platform unified MCP gateway (stdio).",
		Provider:     s.GatewayProvider(),
	})
	return srv.ServeStdio(ctx, stdin, stdout, coremcp.ExecutionMeta{Source: "external_mcp_stdio"})
}

// ListAgentSyncStatuses returns MCP support and sync statuses for all cataloged backends.
func (s *Service) ListAgentSyncStatuses(ctx context.Context) []AgentSyncItem {
	if s.catalog == nil {
		return []AgentSyncItem{}
	}
	expectedURL := s.GatewayURL()
	descriptors := s.catalog.All()
	items := make([]AgentSyncItem, 0, len(descriptors))
	for _, desc := range descriptors {
		item := AgentSyncItem{
			Backend:     string(desc.ID),
			Label:       desc.Label,
			SupportsMCP: desc.SupportsMCP,
			Status:      agents.MCPSyncStatus{Supported: desc.SupportsMCP},
		}
		if desc.SupportsMCP && desc.Embedded {
			item.Status = agents.MCPSyncStatus{
				Supported:   true,
				Configured:  true,
				Synced:      true,
				AutoMounted: true,
				ConfigPath:  "embedded (auto-mounted)",
			}
		} else if desc.SupportsMCP && s.registry != nil {
			if adapter, ok := s.registry.Get(desc.ID); ok {
				if syncer, ok := adapter.(agents.MCPConfigSyncer); ok {
					if st, err := syncer.MCPConfigStatus(ctx, GatewayServerName, expectedURL); err == nil {
						item.Status = st
					} else {
						item.Status.Error = err.Error()
					}
				} else if autoInj, ok := adapter.(agents.MCPAutoInjector); ok && autoInj.MCPAutoInjected() {
					item.Status = agents.MCPSyncStatus{
						Supported:   true,
						Configured:  true,
						Synced:      true,
						AutoMounted: true,
						ConfigPath:  "acp (session auto-injected)",
						URL:         expectedURL,
					}
				}
			}
		}
		items = append(items, item)
	}
	return items
}

// SyncAgent writes the unified MCP gateway config into the target backend's native config.
func (s *Service) SyncAgent(ctx context.Context, backend agents.BackendID) (AgentSyncItem, error) {
	if s.catalog == nil || s.registry == nil {
		return AgentSyncItem{}, ErrUnsupported
	}
	desc, ok := s.catalog.Get(backend)
	if !ok {
		return AgentSyncItem{}, ErrUnsupported
	}
	adapter, found := s.registry.Get(backend)
	if !found {
		return AgentSyncItem{}, ErrUnsupported
	}
	syncer, ok := adapter.(agents.MCPConfigSyncer)
	if !ok || !desc.SupportsMCP {
		return AgentSyncItem{}, ErrUnsupported
	}
	token, err := s.EnsureGatewayToken(ctx)
	if err != nil {
		return AgentSyncItem{}, err
	}
	st, err := syncer.SyncMCPConfig(ctx, agents.MCPGatewayConfig{
		ServerName:  GatewayServerName,
		URL:         s.GatewayURL(),
		BearerToken: token,
	})
	item := AgentSyncItem{
		Backend:     string(desc.ID),
		Label:       desc.Label,
		SupportsMCP: desc.SupportsMCP,
		Status:      st,
	}
	return item, err
}

// UnsyncAgent removes the platform's gateway entry from the target backend's config.
func (s *Service) UnsyncAgent(ctx context.Context, backend agents.BackendID) (AgentSyncItem, error) {
	if s.catalog == nil || s.registry == nil {
		return AgentSyncItem{}, ErrUnsupported
	}
	desc, ok := s.catalog.Get(backend)
	if !ok {
		return AgentSyncItem{}, ErrUnsupported
	}
	adapter, found := s.registry.Get(backend)
	if !found {
		return AgentSyncItem{}, ErrUnsupported
	}
	syncer, ok := adapter.(agents.MCPConfigSyncer)
	if !ok || !desc.SupportsMCP {
		return AgentSyncItem{}, ErrUnsupported
	}
	st, err := syncer.RemoveMCPConfig(ctx, GatewayServerName)
	return AgentSyncItem{
		Backend:     string(desc.ID),
		Label:       desc.Label,
		SupportsMCP: desc.SupportsMCP,
		Status:      st,
	}, err
}

// SyncAllEnabledAgents synchronizes all backends that implement MCPConfigSyncer.
func (s *Service) SyncAllEnabledAgents(ctx context.Context) ([]AgentSyncItem, error) {
	if s.catalog == nil {
		return nil, nil
	}
	var out []AgentSyncItem
	var firstErr error
	for _, desc := range s.catalog.All() {
		if !desc.SupportsMCP {
			continue
		}
		if s.registry != nil {
			if adapter, ok := s.registry.Get(desc.ID); ok {
				if _, ok := adapter.(agents.MCPConfigSyncer); !ok {
					continue
				}
			}
		}
		item, err := s.SyncAgent(ctx, desc.ID)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		out = append(out, item)
	}
	return out, firstErr
}

// --- Internal helpers ---

type gatewayToolProvider struct {
	svc *Service
}

func (g *gatewayToolProvider) ListTools(ctx context.Context) ([]coremcp.Tool, error) {
	execTools := g.svc.ListExecutableTools(ctx, nil, true)
	out := make([]coremcp.Tool, 0, len(execTools))
	for _, t := range execTools {
		ro := t.ReadOnly
		schema := t.Parameters
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		out = append(out, coremcp.Tool{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: schema,
			Annotations: &coremcp.ToolAnnotations{
				ReadOnlyHint: &ro,
			},
		})
	}
	return out, nil
}

func (g *gatewayToolProvider) CallTool(ctx context.Context, name string, args json.RawMessage, meta coremcp.ExecutionMeta) (coremcp.CallToolResult, error) {
	txt, _, err := g.svc.ExecuteTool(ctx, name, string(args), meta)
	if err != nil {
		return coremcp.TextResult(err.Error(), true), nil
	}
	return coremcp.TextResult(txt, false), nil
}

func (s *Service) ensureExternalTools(ctx context.Context, row database.MCPServer) []coremcp.Tool {
	s.mu.RLock()
	mc := s.clients[row.ID]
	s.mu.RUnlock()
	if mc != nil && mc.status == StatusConnected && len(mc.tools) > 0 {
		return mc.tools
	}
	if mc != nil && mc.status == StatusError {
		return nil
	}
	_, _, _, _ = s.ensureExternalClient(ctx, row)
	s.mu.RLock()
	mc = s.clients[row.ID]
	s.mu.RUnlock()
	if mc != nil {
		return mc.tools
	}
	return nil
}

func (s *Service) connectLockFor(serverID uint) *sync.Mutex {
	s.connLock.Lock()
	defer s.connLock.Unlock()
	if s.connMus == nil {
		s.connMus = make(map[uint]*sync.Mutex)
	}
	m, ok := s.connMus[serverID]
	if !ok {
		m = &sync.Mutex{}
		s.connMus[serverID] = m
	}
	return m
}

func (s *Service) ensureExternalClient(ctx context.Context, row database.MCPServer) (*coremcp.Client, map[string]string, map[string]string, error) {
	envMap := s.repo.loadSecretMap(ctx, row.EnvSecretRef)
	headersMap := s.repo.loadSecretMap(ctx, row.HeadersSecretRef)

	s.mu.RLock()
	mc := s.clients[row.ID]
	s.mu.RUnlock()
	if mc != nil && mc.client != nil && mc.status == StatusConnected {
		return mc.client, envMap, headersMap, nil
	}

	srvMu := s.connectLockFor(row.ID)
	srvMu.Lock()
	defer srvMu.Unlock()

	s.mu.RLock()
	mc = s.clients[row.ID]
	s.mu.RUnlock()
	if mc != nil && mc.client != nil && mc.status == StatusConnected {
		return mc.client, envMap, headersMap, nil
	}

	spec := buildSpec(row, envMap, headersMap)
	client, err := coremcp.Connect(ctx, spec)
	if err != nil {
		s.mu.Lock()
		s.clients[row.ID] = &managedClient{
			status:    StatusError,
			lastError: redactSecrets(err.Error(), envMap, headersMap),
		}
		s.mu.Unlock()
		return nil, envMap, headersMap, err
	}
	tools, listErr := client.ListTools(ctx)
	if listErr != nil {
		_ = client.Close()
		s.mu.Lock()
		s.clients[row.ID] = &managedClient{
			status:    StatusError,
			lastError: redactSecrets(listErr.Error(), envMap, headersMap),
		}
		s.mu.Unlock()
		return nil, envMap, headersMap, listErr
	}

	s.mu.Lock()
	if prev := s.clients[row.ID]; prev != nil && prev.client != nil {
		_ = prev.client.Close()
	}
	s.clients[row.ID] = &managedClient{
		client: client,
		status: StatusConnected,
		tools:  tools,
	}
	s.mu.Unlock()
	return client, envMap, headersMap, nil
}

func (s *Service) resolveOriginalToolName(serverID uint, sanitized string) string {
	s.mu.RLock()
	mc := s.clients[serverID]
	s.mu.RUnlock()
	if mc == nil {
		return sanitized
	}
	for _, t := range mc.tools {
		if t.Name == sanitized || sanitizeToolToken(t.Name) == sanitized {
			return t.Name
		}
	}
	return sanitized
}

func (s *Service) disconnectServer(id uint) {
	s.mu.Lock()
	mc := s.clients[id]
	delete(s.clients, id)
	s.mu.Unlock()
	if mc != nil && mc.client != nil {
		_ = mc.client.Close()
	}
}

func (s *Service) externalDTO(ctx context.Context, row database.MCPServer) ServerDTO {
	return s.externalDTOWithConfigs(ctx, row, s.loadServerToolConfigMap(row.Slug))
}

func (s *Service) builtinDTO(ctx context.Context, b BuiltinRegistration, serverCfgs map[string]database.MCPToolConfig) ServerDTO {
	enabled := true
	if b.IsEnabled != nil {
		enabled = b.IsEnabled()
	}
	var tools []coremcp.Tool
	if b.Provider != nil {
		tools, _ = b.Provider.ListTools(ctx)
	}
	summaries := make([]ToolSummary, 0, len(tools))
	enabledCount := 0
	for _, t := range tools {
		var tc *database.MCPToolConfig
		if serverCfgs != nil {
			if found, ok := serverCfgs[t.Name]; ok {
				tc = &found
			}
		}
		summary := toToolSummary(b.Slug, b.Name, KindBuiltin, t, tc)
		if summary.Enabled {
			enabledCount++
		}
		summaries = append(summaries, summary)
	}
	status := StatusDisabled
	if enabled {
		status = StatusConnected
	}
	return ServerDTO{
		ID:               0,
		Kind:             KindBuiltin,
		Slug:             b.Slug,
		Name:             b.Name,
		Description:      b.Description,
		Transport:        KindBuiltin,
		Enabled:          enabled,
		Status:           status,
		Tools:            summaries,
		ToolCount:        len(summaries),
		EnabledToolCount: enabledCount,
	}
}

func (s *Service) externalDTOWithConfigs(ctx context.Context, row database.MCPServer, serverCfgs map[string]database.MCPToolConfig) ServerDTO {
	var args []string
	if strings.TrimSpace(row.ArgsJSON) != "" {
		_ = json.Unmarshal([]byte(row.ArgsJSON), &args)
	}
	envMap := s.repo.loadSecretMap(ctx, row.EnvSecretRef)
	headersMap := s.repo.loadSecretMap(ctx, row.HeadersSecretRef)

	s.mu.RLock()
	mc := s.clients[row.ID]
	s.mu.RUnlock()

	status := StatusDisconnected
	lastErr := ""
	var summaries []ToolSummary
	enabledCount := 0
	if !row.Enabled {
		status = StatusDisabled
	} else if mc != nil {
		status = mc.status
		lastErr = mc.lastError
		summaries = make([]ToolSummary, 0, len(mc.tools))
		for _, t := range mc.tools {
			var tc *database.MCPToolConfig
			if serverCfgs != nil {
				if found, ok := serverCfgs[t.Name]; ok {
					tc = &found
				}
			}
			summary := toToolSummary(row.Slug, row.Name, KindExternal, t, tc)
			if summary.Enabled {
				enabledCount++
			}
			summaries = append(summaries, summary)
		}
	}
	if summaries == nil {
		summaries = []ToolSummary{}
	}

	created := row.CreatedAt
	updated := row.UpdatedAt
	return ServerDTO{
		ID:               row.ID,
		Kind:             KindExternal,
		Slug:             row.Slug,
		Name:             row.Name,
		Description:      row.Description,
		Transport:        row.Transport,
		Enabled:          row.Enabled,
		Command:          row.Command,
		Args:             args,
		Cwd:              row.Cwd,
		URL:              row.URL,
		TimeoutSeconds:   row.TimeoutSeconds,
		EnvKeys:          sortedMapKeys(envMap),
		HeaderKeys:       sortedMapKeys(headersMap),
		HasEnvSecrets:    len(envMap) > 0,
		HasHeaderSecrets: len(headersMap) > 0,
		Status:           status,
		LastError:        lastErr,
		Tools:            summaries,
		ToolCount:        len(summaries),
		EnabledToolCount: enabledCount,
		CreatedAt:        &created,
		UpdatedAt:        &updated,
	}
}

func (s *Service) loadAllToolConfigMap() map[string]map[string]database.MCPToolConfig {
	rows, err := s.repo.ListAllToolConfigs()
	if err != nil || len(rows) == 0 {
		return nil
	}
	out := make(map[string]map[string]database.MCPToolConfig)
	for _, r := range rows {
		if out[r.ServerSlug] == nil {
			out[r.ServerSlug] = make(map[string]database.MCPToolConfig)
		}
		out[r.ServerSlug][r.RawName] = r
	}
	return out
}

func (s *Service) loadServerToolConfigMap(slug string) map[string]database.MCPToolConfig {
	rows, err := s.repo.ListToolConfigsByServer(slug)
	if err != nil || len(rows) == 0 {
		return nil
	}
	out := make(map[string]database.MCPToolConfig, len(rows))
	for _, r := range rows {
		out[r.RawName] = r
	}
	return out
}

func (s *Service) checkToolAliasConflict(ctx context.Context, targetSlug, targetRawName, alias string) error {
	servers, err := s.ListServers(ctx)
	if err == nil {
		for _, srv := range servers {
			for _, t := range srv.Tools {
				if srv.Slug == targetSlug && t.RawName == targetRawName {
					continue
				}
				if t.Name == alias {
					return fmt.Errorf("%w: %q is already used by %s/%s", ErrToolConflict, alias, srv.Slug, t.RawName)
				}
			}
		}
	}
	rows, err := s.repo.ListAllToolConfigs()
	if err == nil {
		for _, r := range rows {
			if r.ServerSlug == targetSlug && r.RawName == targetRawName {
				continue
			}
			if strings.TrimSpace(r.Alias) == alias {
				return fmt.Errorf("%w: %q is already assigned to %s/%s", ErrToolConflict, alias, r.ServerSlug, r.RawName)
			}
		}
	}
	return nil
}

func resolveExternalTargetByName(name string, cfgMap map[string]map[string]database.MCPToolConfig) (slug, rawName string, cfg *database.MCPToolConfig, matched bool) {
	for srvSlug, tools := range cfgMap {
		for rName, tc := range tools {
			if strings.TrimSpace(tc.Alias) == name {
				tcCopy := tc
				return srvSlug, rName, &tcCopy, true
			}
		}
	}
	return "", "", nil, false
}

func effectiveToolPresentation(serverSlug, serverName, kind string, t coremcp.Tool, cfg *database.MCPToolConfig) (exposedName, effectiveDesc, rawDesc string, enabled bool) {
	enabled = true
	if cfg != nil {
		enabled = cfg.Enabled
	}

	exposedName = t.Name
	if kind == KindExternal {
		exposedName = externalToolName(serverSlug, t.Name)
	}
	if cfg != nil && strings.TrimSpace(cfg.Alias) != "" {
		exposedName = strings.TrimSpace(cfg.Alias)
	}

	rawDesc = t.Description
	effectiveDesc = rawDesc
	if kind == KindExternal {
		effectiveDesc = fmt.Sprintf("[%s] %s", serverName, rawDesc)
	}
	if cfg != nil && strings.TrimSpace(cfg.Description) != "" {
		effectiveDesc = strings.TrimSpace(cfg.Description)
	}
	return exposedName, effectiveDesc, rawDesc, enabled
}

func (s *Service) validateExternalInput(input ServerInput, existing *database.MCPServer) (database.MCPServer, map[string]string, map[string]string, error) {
	slug := strings.ToLower(strings.TrimSpace(input.Slug))
	if slug == "" && existing != nil {
		slug = existing.Slug
	}
	if !slugPattern.MatchString(slug) {
		return database.MCPServer{}, nil, nil, fmt.Errorf("%w: slug must match [a-z0-9][a-z0-9_-]*", ErrInvalidServer)
	}
	if reservedSlugs[slug] {
		return database.MCPServer{}, nil, nil, fmt.Errorf("%w: slug %q is reserved", ErrInvalidServer, slug)
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return database.MCPServer{}, nil, nil, fmt.Errorf("%w: name is required", ErrInvalidServer)
	}
	transport := strings.ToLower(strings.TrimSpace(input.Transport))
	if transport == "" {
		if strings.TrimSpace(input.URL) != "" {
			transport = coremcp.TransportHTTP
		} else {
			transport = coremcp.TransportStdio
		}
	}
	if transport != coremcp.TransportStdio && transport != coremcp.TransportHTTP {
		return database.MCPServer{}, nil, nil, fmt.Errorf("%w: unsupported transport %q", ErrInvalidServer, transport)
	}

	command := strings.TrimSpace(input.Command)
	rawURL := strings.TrimSpace(input.URL)
	if transport == coremcp.TransportStdio && command == "" {
		return database.MCPServer{}, nil, nil, fmt.Errorf("%w: command is required for stdio server", ErrInvalidServer)
	}
	if transport == coremcp.TransportHTTP {
		u, err := url.Parse(rawURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return database.MCPServer{}, nil, nil, fmt.Errorf("%w: valid http(s) url is required", ErrInvalidServer)
		}
	}

	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	} else if existing != nil {
		enabled = existing.Enabled
	}
	timeout := input.TimeoutSeconds
	if timeout <= 0 {
		timeout = 60
	}
	argsJSON, _ := json.Marshal(input.Args)

	row := database.MCPServer{
		Slug:           slug,
		Name:           name,
		Description:    strings.TrimSpace(input.Description),
		Transport:      transport,
		Enabled:        enabled,
		Command:        command,
		ArgsJSON:       string(argsJSON),
		Cwd:            strings.TrimSpace(input.Cwd),
		URL:            rawURL,
		TimeoutSeconds: timeout,
	}
	if existing != nil {
		row.ID = existing.ID
		row.CreatedAt = existing.CreatedAt
	}
	return row, sanitizeStringMap(input.Env), sanitizeStringMap(input.Headers), nil
}

func buildSpec(row database.MCPServer, envMap, headersMap map[string]string) coremcp.ServerSpec {
	var args []string
	if strings.TrimSpace(row.ArgsJSON) != "" {
		_ = json.Unmarshal([]byte(row.ArgsJSON), &args)
	}
	return coremcp.ServerSpec{
		Name:           row.Name,
		Transport:      row.Transport,
		Command:        row.Command,
		Args:           args,
		Cwd:            row.Cwd,
		Env:            envMap,
		URL:            row.URL,
		Headers:        headersMap,
		TimeoutSeconds: row.TimeoutSeconds,
	}
}

func toToolSummary(serverSlug, serverName, kind string, t coremcp.Tool, cfg *database.MCPToolConfig) ToolSummary {
	ro := t.Annotations != nil && t.Annotations.ReadOnlyHint != nil && *t.Annotations.ReadOnlyHint
	exposedName, effectiveDesc, rawDesc, enabled := effectiveToolPresentation(serverSlug, serverName, kind, t, cfg)
	var alias, customDesc string
	if cfg != nil {
		alias = strings.TrimSpace(cfg.Alias)
		customDesc = strings.TrimSpace(cfg.Description)
	}
	return ToolSummary{
		Name:              exposedName,
		RawName:           t.Name,
		Alias:             alias,
		Description:       effectiveDesc,
		RawDescription:    rawDesc,
		CustomDescription: customDesc,
		InputSchema:       t.InputSchema,
		ReadOnly:          ro,
		Enabled:           enabled,
		ServerSlug:        serverSlug,
		Kind:              kind,
	}
}

func externalToolName(slug, rawTool string) string {
	return slug + "__" + sanitizeToolToken(rawTool)
}

func sanitizeToolToken(name string) string {
	cleaned := toolNameCleaner.ReplaceAllString(strings.TrimSpace(name), "_")
	cleaned = strings.Trim(cleaned, "_")
	if cleaned == "" {
		return "tool"
	}
	return cleaned
}

func sanitizeStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		out[k] = v
	}
	return out
}

func sortedMapKeys(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func maskToken(token string) string {
	if len(token) <= 10 {
		if token == "" {
			return ""
		}
		return "****"
	}
	return token[:8] + "..." + token[len(token)-4:]
}

func redactSecrets(text string, maps ...map[string]string) string {
	var vals []string
	for _, m := range maps {
		for _, v := range m {
			if strings.TrimSpace(v) != "" {
				vals = append(vals, v)
			}
		}
	}
	redacted := secrets.Redact(text, vals...)
	return agents.RedactSecrets(redacted)
}

func truncateOutput(s string) string {
	runes := []rune(s)
	if len(runes) <= maxToolOutputRunes {
		return s
	}
	return string(runes[:maxToolOutputRunes]) + "\n...(output truncated)"
}
