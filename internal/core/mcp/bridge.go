package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// HTTPBridgeOptions configures the stdio-to-Streamable-HTTP MCP bridge.
type HTTPBridgeOptions struct {
	URL         string
	BearerToken string
	HTTPClient  *http.Client
	Timeout     time.Duration
}

// ServeHTTPStdioBridge forwards newline-delimited JSON-RPC 2.0 MCP messages
// from stdin to a Streamable HTTP MCP endpoint and writes responses to stdout.
func ServeHTTPStdioBridge(ctx context.Context, opts HTTPBridgeOptions, stdin io.Reader, stdout io.Writer) error {
	targetURL := strings.TrimSpace(opts.URL)
	if targetURL == "" {
		return errors.New("mcp bridge: target url is required")
	}

	client := opts.HTTPClient
	if client == nil {
		timeout := opts.Timeout
		if timeout <= 0 {
			timeout = defaultCallTimeout
		}
		client = &http.Client{Timeout: timeout}
	}

	reader := bufio.NewReader(stdin)
	var writeMu sync.Mutex
	var sessionID string

	writeLine := func(payload []byte) error {
		trimmed := bytes.TrimSpace(payload)
		if len(trimmed) == 0 {
			return nil
		}
		var compacted bytes.Buffer
		if err := json.Compact(&compacted, trimmed); err == nil {
			trimmed = compacted.Bytes()
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		if _, err := stdout.Write(trimmed); err != nil {
			return err
		}
		_, err := stdout.Write([]byte("\n"))
		return err
	}

	writeError := func(id json.RawMessage, code int, msg string) error {
		if len(bytes.TrimSpace(id)) == 0 || string(bytes.TrimSpace(id)) == "null" {
			return nil
		}
		encoded, err := json.Marshal(RPCResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error: &RPCError{
				Code:    code,
				Message: msg,
			},
		})
		if err != nil {
			return err
		}
		return writeLine(encoded)
	}

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line, readErr := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			var rpcReq RPCRequest
			if err := json.Unmarshal(trimmed, &rpcReq); err != nil {
				if wErr := writeError(json.RawMessage("null"), ErrCodeParse, "invalid JSON"); wErr != nil {
					return wErr
				}
			} else {
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(trimmed))
				if err != nil {
					if wErr := writeError(rpcReq.ID, ErrCodeInternal, err.Error()); wErr != nil {
						return wErr
					}
				} else {
					req.Header.Set("Content-Type", "application/json")
					req.Header.Set("Accept", "application/json, text/event-stream")
					if tok := strings.TrimSpace(opts.BearerToken); tok != "" {
						req.Header.Set("Authorization", "Bearer "+tok)
					}
					if sessionID != "" {
						req.Header.Set("Mcp-Session-Id", sessionID)
					}

					resp, doErr := client.Do(req)
					if doErr != nil {
						if wErr := writeError(rpcReq.ID, ErrCodeInternal, fmt.Sprintf("bridge post failed: %v", doErr)); wErr != nil {
							return wErr
						}
					} else {
						if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
							sessionID = sid
						}
						body, rErr := io.ReadAll(resp.Body)
						_ = resp.Body.Close()
						if rErr != nil {
							if wErr := writeError(rpcReq.ID, ErrCodeInternal, fmt.Sprintf("bridge read failed: %v", rErr)); wErr != nil {
								return wErr
							}
						} else if resp.StatusCode >= 400 {
							msg := strings.TrimSpace(string(body))
							if msg == "" {
								msg = resp.Status
							}
							if wErr := writeError(rpcReq.ID, ErrCodeInternal, fmt.Sprintf("http %d: %s", resp.StatusCode, msg)); wErr != nil {
								return wErr
							}
						} else if resp.StatusCode != http.StatusAccepted && len(bytes.TrimSpace(body)) > 0 {
							ct := strings.ToLower(resp.Header.Get("Content-Type"))
							if strings.Contains(ct, "text/event-stream") {
								for _, sseLine := range strings.Split(string(body), "\n") {
									if strings.HasPrefix(sseLine, "data:") {
										data := strings.TrimSpace(strings.TrimPrefix(sseLine, "data:"))
										if data != "" {
											if wErr := writeLine([]byte(data)); wErr != nil {
												return wErr
											}
										}
									}
								}
							} else {
								if wErr := writeLine(body); wErr != nil {
									return wErr
								}
							}
						}
					}
				}
			}
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}
