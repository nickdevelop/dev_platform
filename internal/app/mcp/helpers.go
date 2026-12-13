package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"devplatform/internal/app/database"
	"devplatform/internal/app/secrets"
	"devplatform/internal/core/agents"
	coremcp "devplatform/internal/core/mcp"
)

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
