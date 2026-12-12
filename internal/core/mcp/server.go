package mcp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Server exposes a ToolProvider over MCP JSON-RPC 2.0 (Streamable HTTP and stdio).
type Server struct {
	info         Implementation
	instructions string
	provider     ToolProvider

	mu       sync.Mutex
	sessions map[string]time.Time
}

// ServerOptions configures an MCP Server.
type ServerOptions struct {
	Name         string
	Version      string
	Instructions string
	Provider     ToolProvider
}

// NewServer constructs an MCP Server backed by opts.Provider.
func NewServer(opts ServerOptions) *Server {
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = "dev_platform"
	}
	version := strings.TrimSpace(opts.Version)
	if version == "" {
		version = "1.0.0"
	}
	return &Server{
		info:         Implementation{Name: name, Version: version},
		instructions: opts.Instructions,
		provider:     opts.Provider,
		sessions:     make(map[string]time.Time),
	}
}

// HandleMessage processes one JSON-RPC 2.0 request or notification.
// Notifications (requests without ID) return nil response and nil error.
func (s *Server) HandleMessage(ctx context.Context, raw []byte, meta ExecutionMeta) *RPCResponse {
	var req RPCRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return &RPCResponse{
			JSONRPC: "2.0",
			Error:   &RPCError{Code: ErrCodeParse, Message: "invalid JSON"},
		}
	}
	if req.JSONRPC != "" && req.JSONRPC != "2.0" {
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: ErrCodeInvalidRequest, Message: "unsupported jsonrpc version"},
		}
	}
	isNotification := len(bytes.TrimSpace(req.ID)) == 0 || string(bytes.TrimSpace(req.ID)) == "null"

	switch req.Method {
	case "initialize":
		var params InitializeParams
		if len(bytes.TrimSpace(req.Params)) > 0 {
			_ = json.Unmarshal(req.Params, &params)
		}
		ver := negotiateProtocolVersion(params.ProtocolVersion)
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: InitializeResult{
				ProtocolVersion: ver,
				Capabilities: ServerCapabilities{
					Tools: &ToolsCapability{ListChanged: false},
				},
				ServerInfo:   s.info,
				Instructions: s.instructions,
			},
		}
	case "notifications/initialized", "notifications/cancelled":
		return nil
	case "ping":
		if isNotification {
			return nil
		}
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}
	case "tools/list":
		if s.provider == nil {
			return &RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  ListToolsResult{Tools: []Tool{}},
			}
		}
		tools, err := s.provider.ListTools(ctx)
		if err != nil {
			return &RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &RPCError{Code: ErrCodeInternal, Message: err.Error()},
			}
		}
		if tools == nil {
			tools = []Tool{}
		}
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  ListToolsResult{Tools: tools},
		}
	case "tools/call":
		var params CallToolParams
		if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.Name) == "" {
			return &RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &RPCError{Code: ErrCodeInvalidParams, Message: "invalid tools/call params"},
			}
		}
		if s.provider == nil {
			return &RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &RPCError{Code: ErrCodeInternal, Message: "no tool provider configured"},
			}
		}
		res, err := s.provider.CallTool(ctx, params.Name, params.Arguments, meta)
		if err != nil {
			return &RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  TextResult(err.Error(), true),
			}
		}
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  res,
		}
	default:
		if isNotification {
			return nil
		}
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: ErrCodeMethodNotFound, Message: fmt.Sprintf("method %q not found", req.Method)},
		}
	}
}

func negotiateProtocolVersion(requested string) string {
	req := strings.TrimSpace(requested)
	for _, supported := range SupportedProtocolVersions {
		if req == supported {
			return supported
		}
	}
	return ProtocolVersion
}

// ServeStdio runs a line-delimited JSON-RPC 2.0 MCP server loop on stdin/stdout.
func (s *Server) ServeStdio(ctx context.Context, stdin io.Reader, stdout io.Writer, meta ExecutionMeta) error {
	scanner := bufio.NewScanner(stdin)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var writeMu sync.Mutex
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		resp := s.HandleMessage(ctx, line, meta)
		if resp == nil {
			continue
		}
		encoded, err := json.Marshal(resp)
		if err != nil {
			continue
		}
		writeMu.Lock()
		_, wErr := stdout.Write(append(encoded, '\n'))
		writeMu.Unlock()
		if wErr != nil {
			return wErr
		}
	}
	return scanner.Err()
}

// HTTPOptions configures the Streamable HTTP handler.
type HTTPOptions struct {
	// Authorize checks incoming HTTP requests; returning false rejects with 401.
	Authorize func(r *http.Request) bool
	// Source identifies the caller source recorded in ExecutionMeta.
	Source string
	// KeepAliveInterval overrides the SSE keep-alive ticker interval (default 20s).
	KeepAliveInterval time.Duration
}

// HTTPHandler returns an http.Handler implementing MCP Streamable HTTP.
func (s *Server) HTTPHandler(opts HTTPOptions) http.Handler {
	source := strings.TrimSpace(opts.Source)
	if source == "" {
		source = "external_mcp"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if opts.Authorize != nil && !opts.Authorize(r) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}

		switch r.Method {
		case http.MethodPost:
			body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
			if err != nil {
				http.Error(w, "failed to read body", http.StatusBadRequest)
				return
			}
			trimmed := bytes.TrimSpace(body)
			if len(trimmed) == 0 {
				http.Error(w, "empty request body", http.StatusBadRequest)
				return
			}
			meta := ExecutionMeta{Source: source}
			resp := s.HandleMessage(r.Context(), trimmed, meta)
			if resp == nil {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			if resp.Error == nil {
				var req RPCRequest
				if json.Unmarshal(trimmed, &req) == nil && req.Method == "initialize" {
					sid := s.issueSessionID()
					w.Header().Set("Mcp-Session-Id", sid)
				}
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(resp)

		case http.MethodGet:
			// Streamable HTTP optional SSE notification stream.
			rc := http.NewResponseController(w)
			_ = rc.SetWriteDeadline(time.Time{})
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("Connection", "keep-alive")
			w.WriteHeader(http.StatusOK)
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			interval := opts.KeepAliveInterval
			if interval <= 0 {
				interval = 20 * time.Second
			}
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-r.Context().Done():
					return
				case <-ticker.C:
					_ = rc.SetWriteDeadline(time.Now().Add(15 * time.Second))
					if _, err := w.Write([]byte(": keep-alive\n\n")); err != nil {
						return
					}
					if flusher, ok := w.(http.Flusher); ok {
						flusher.Flush()
					}
				}
			}

		case http.MethodDelete:
			sid := strings.TrimSpace(r.Header.Get("Mcp-Session-Id"))
			if sid != "" {
				s.mu.Lock()
				delete(s.sessions, sid)
				s.mu.Unlock()
			}
			w.WriteHeader(http.StatusNoContent)

		default:
			w.Header().Set("Allow", "GET, POST, DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
}

func (s *Server) issueSessionID() string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	sid := hex.EncodeToString(raw[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	for id, ts := range s.sessions {
		if now.Sub(ts) > 24*time.Hour {
			delete(s.sessions, id)
		}
	}
	s.sessions[sid] = now
	return sid
}
