package mcp

import (
	"context"

	"devplatform/internal/core/agents"
)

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
