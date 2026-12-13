package mcp

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	coremcp "devplatform/internal/core/mcp"
)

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
