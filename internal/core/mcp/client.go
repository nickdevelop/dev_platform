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
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"devplatform/internal/core/platform"
)

const (
	defaultStartupTimeout = 15 * time.Second
	defaultCallTimeout    = 60 * time.Second
	maxStderrCapture      = 4096
)

// Client connects to an external MCP server over stdio or Streamable HTTP.
type Client struct {
	spec       ServerSpec
	httpClient *http.Client

	mu        sync.Mutex
	transport clientTransport
	closed    bool
}

type clientTransport interface {
	request(ctx context.Context, method string, params any, result any) error
	notify(ctx context.Context, method string, params any) error
	close() error
}

// Connect establishes and initializes an MCP client session according to spec.
func Connect(ctx context.Context, spec ServerSpec) (*Client, error) {
	timeout := time.Duration(spec.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = defaultCallTimeout
	}

	c := &Client{
		spec: spec,
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}

	var tr clientTransport
	var err error
	switch strings.ToLower(strings.TrimSpace(spec.Transport)) {
	case "", TransportStdio:
		tr, err = newStdioTransport(spec)
	case TransportHTTP, "streamable-http", "streamable_http":
		tr, err = newHTTPTransport(spec, c.httpClient)
	default:
		return nil, fmt.Errorf("mcp: unsupported transport %q", spec.Transport)
	}
	if err != nil {
		return nil, err
	}
	c.transport = tr

	initTimeout := defaultStartupTimeout
	if timeout < initTimeout {
		initTimeout = timeout
	}
	initCtx, cancel := context.WithTimeout(ctx, initTimeout)
	defer cancel()

	var initRes InitializeResult
	err = tr.request(initCtx, "initialize", InitializeParams{
		ProtocolVersion: ProtocolVersion,
		Capabilities:    map[string]any{},
		ClientInfo: Implementation{
			Name:    "dev_platform",
			Version: "1.0.0",
		},
	}, &initRes)
	if err != nil {
		_ = tr.close()
		return nil, fmt.Errorf("mcp initialize (%s): %w", spec.Name, err)
	}

	_ = tr.notify(initCtx, "notifications/initialized", map[string]any{})
	return c, nil
}

// Ping verifies the remote MCP server responds.
func (c *Client) Ping(ctx context.Context) error {
	c.mu.Lock()
	tr := c.transport
	closed := c.closed
	c.mu.Unlock()
	if closed || tr == nil {
		return errors.New("mcp: client is closed")
	}
	var out map[string]any
	return tr.request(ctx, "ping", map[string]any{}, &out)
}

// ListTools fetches all tools offered by the MCP server, following pagination cursors.
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	c.mu.Lock()
	tr := c.transport
	closed := c.closed
	c.mu.Unlock()
	if closed || tr == nil {
		return nil, errors.New("mcp: client is closed")
	}

	var all []Tool
	cursor := ""
	for page := 0; page < 32; page++ {
		var params any
		if cursor != "" {
			params = map[string]string{"cursor": cursor}
		} else {
			params = map[string]any{}
		}
		var res ListToolsResult
		if err := tr.request(ctx, "tools/list", params, &res); err != nil {
			return nil, err
		}
		all = append(all, res.Tools...)
		if strings.TrimSpace(res.NextCursor) == "" {
			break
		}
		cursor = res.NextCursor
	}
	return all, nil
}

// CallTool invokes a named tool on the MCP server.
func (c *Client) CallTool(ctx context.Context, name string, args json.RawMessage) (CallToolResult, error) {
	c.mu.Lock()
	tr := c.transport
	closed := c.closed
	c.mu.Unlock()
	if closed || tr == nil {
		return CallToolResult{}, errors.New("mcp: client is closed")
	}

	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage(`{}`)
	}
	var res CallToolResult
	if err := tr.request(ctx, "tools/call", CallToolParams{
		Name:      name,
		Arguments: args,
	}, &res); err != nil {
		return CallToolResult{}, err
	}
	return res, nil
}

// Close closes the underlying transport and terminates any owned subprocess.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	tr := c.transport
	c.transport = nil
	c.mu.Unlock()
	if tr != nil {
		return tr.close()
	}
	return nil
}

// --- Stdio transport ---

type stdioTransport struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	done   chan struct{}
	nextID atomic.Int64

	writeMu   sync.Mutex
	pendingMu sync.Mutex
	pending   map[string]chan rpcEnvelope
	stderr    *limitedRingBuffer
	closed    atomic.Bool
}

type rpcEnvelope struct {
	resp *RPCResponse
	err  error
}

func newStdioTransport(spec ServerSpec) (*stdioTransport, error) {
	if strings.TrimSpace(spec.Command) == "" {
		return nil, errors.New("mcp: stdio command is required")
	}
	cmd := exec.Command(spec.Command, spec.Args...)
	if strings.TrimSpace(spec.Cwd) != "" {
		cmd.Dir = spec.Cwd
	}
	if len(spec.Env) > 0 {
		env := os.Environ()
		for k, v := range spec.Env {
			if strings.TrimSpace(k) != "" {
				env = append(env, k+"="+v)
			}
		}
		cmd.Env = env
	}
	if err := platform.New().Process().Configure(cmd); err != nil {
		return nil, fmt.Errorf("mcp: configure process: %w", err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp: stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("mcp: stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("mcp: stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, fmt.Errorf("mcp: start %q: %w", spec.Command, err)
	}
	if err := platform.New().Process().Attach(cmd.Process); err != nil {
		_ = platform.New().Process().Terminate(cmd.Process.Pid)
		_ = cmd.Wait()
		return nil, fmt.Errorf("mcp: supervise %q: %w", spec.Command, err)
	}

	t := &stdioTransport{
		cmd:     cmd,
		stdin:   stdin,
		done:    make(chan struct{}),
		pending: make(map[string]chan rpcEnvelope),
		stderr:  &limitedRingBuffer{max: maxStderrCapture},
	}

	go func() {
		_, _ = io.Copy(t.stderr, stderr)
	}()
	go t.readLoop(stdout)
	return t, nil
}

func (t *stdioTransport) readLoop(stdout io.ReadCloser) {
	defer close(t.done)
	defer func() {
		_ = t.cmd.Wait()
		t.failAllPending(fmt.Errorf("mcp process exited (%s)", strings.TrimSpace(t.stderr.String())))
	}()

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var resp RPCResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			continue
		}
		if len(resp.ID) == 0 || string(resp.ID) == "null" {
			continue
		}
		key := string(bytes.TrimSpace(resp.ID))
		t.pendingMu.Lock()
		ch, ok := t.pending[key]
		if ok {
			delete(t.pending, key)
		}
		t.pendingMu.Unlock()
		if ok {
			ch <- rpcEnvelope{resp: &resp}
		}
	}
}

func (t *stdioTransport) failAllPending(err error) {
	t.closed.Store(true)
	t.pendingMu.Lock()
	pending := t.pending
	t.pending = make(map[string]chan rpcEnvelope)
	t.pendingMu.Unlock()
	for _, ch := range pending {
		ch <- rpcEnvelope{err: err}
	}
}

func (t *stdioTransport) request(ctx context.Context, method string, params any, result any) error {
	if t.closed.Load() {
		return errors.New("mcp: stdio transport closed")
	}
	id := t.nextID.Add(1)
	idRaw := json.RawMessage(fmt.Sprintf("%d", id))
	key := string(idRaw)

	rawParams, err := json.Marshal(params)
	if err != nil {
		return err
	}
	req := RPCRequest{
		JSONRPC: "2.0",
		ID:      idRaw,
		Method:  method,
		Params:  rawParams,
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}

	ch := make(chan rpcEnvelope, 1)
	t.pendingMu.Lock()
	if t.closed.Load() {
		t.pendingMu.Unlock()
		return errors.New("mcp: stdio transport closed")
	}
	t.pending[key] = ch
	t.pendingMu.Unlock()

	t.writeMu.Lock()
	_, writeErr := t.stdin.Write(append(payload, '\n'))
	t.writeMu.Unlock()
	if writeErr != nil {
		t.pendingMu.Lock()
		delete(t.pending, key)
		t.pendingMu.Unlock()
		return fmt.Errorf("mcp stdio write: %w", writeErr)
	}

	select {
	case <-ctx.Done():
		t.pendingMu.Lock()
		delete(t.pending, key)
		t.pendingMu.Unlock()
		return ctx.Err()
	case env := <-ch:
		if env.err != nil {
			return env.err
		}
		if env.resp.Error != nil {
			return env.resp.Error
		}
		if result != nil && env.resp.Result != nil {
			raw, err := json.Marshal(env.resp.Result)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(raw, result); err != nil {
				return err
			}
		}
		return nil
	}
}

func (t *stdioTransport) notify(ctx context.Context, method string, params any) error {
	if t.closed.Load() {
		return errors.New("mcp: stdio transport closed")
	}
	rawParams, err := json.Marshal(params)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(RPCRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  rawParams,
	})
	if err != nil {
		return err
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	_, err = t.stdin.Write(append(payload, '\n'))
	return err
}

func (t *stdioTransport) close() error {
	if !t.closed.CompareAndSwap(false, true) {
		return nil
	}
	_ = t.stdin.Close()
	select {
	case <-t.done:
		return nil
	case <-time.After(1500 * time.Millisecond):
		if t.cmd.Process != nil {
			_ = platform.New().Process().Terminate(t.cmd.Process.Pid)
		}
		select {
		case <-t.done:
		case <-time.After(1500 * time.Millisecond):
		}
		return nil
	}
}

// --- Streamable HTTP transport ---

type httpTransport struct {
	url       string
	headers   map[string]string
	client    *http.Client
	nextID    atomic.Int64
	mu        sync.Mutex
	sessionID string
}

func newHTTPTransport(spec ServerSpec, client *http.Client) (*httpTransport, error) {
	u := strings.TrimSpace(spec.URL)
	if u == "" {
		return nil, errors.New("mcp: http url is required")
	}
	headers := make(map[string]string, len(spec.Headers))
	for k, v := range spec.Headers {
		if strings.TrimSpace(k) != "" {
			headers[k] = v
		}
	}
	return &httpTransport{
		url:     u,
		headers: headers,
		client:  client,
	}, nil
}

func (t *httpTransport) request(ctx context.Context, method string, params any, result any) error {
	id := t.nextID.Add(1)
	idRaw := json.RawMessage(fmt.Sprintf("%d", id))
	rawParams, err := json.Marshal(params)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(RPCRequest{
		JSONRPC: "2.0",
		ID:      idRaw,
		Method:  method,
		Params:  rawParams,
	})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	t.mu.Lock()
	sid := t.sessionID
	t.mu.Unlock()
	if sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}

	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if newSID := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); newSID != "" {
		t.mu.Lock()
		t.sessionID = newSID
		t.mu.Unlock()
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		return fmt.Errorf("mcp http %d: %s", resp.StatusCode, msg)
	}

	var rpcResp RPCResponse
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		parsed, err := extractSSERPCResponse(body, string(idRaw))
		if err != nil {
			return err
		}
		rpcResp = parsed
	} else {
		if err := json.Unmarshal(body, &rpcResp); err != nil {
			return fmt.Errorf("mcp decode response: %w", err)
		}
	}

	if rpcResp.Error != nil {
		return rpcResp.Error
	}
	if result != nil && rpcResp.Result != nil {
		raw, err := json.Marshal(rpcResp.Result)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, result); err != nil {
			return err
		}
	}
	return nil
}

func (t *httpTransport) notify(ctx context.Context, method string, params any) error {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(RPCRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  rawParams,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	t.mu.Lock()
	sid := t.sessionID
	t.mu.Unlock()
	if sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

func (t *httpTransport) close() error {
	t.mu.Lock()
	sid := t.sessionID
	t.sessionID = ""
	t.mu.Unlock()
	if sid == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, t.url, nil)
	if err != nil {
		return nil
	}
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Mcp-Session-Id", sid)
	resp, err := t.client.Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
	return nil
}

func extractSSERPCResponse(body []byte, wantID string) (RPCResponse, error) {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var dataLines []string
	var fallback *RPCResponse

	flush := func() (*RPCResponse, bool) {
		if len(dataLines) == 0 {
			return nil, false
		}
		joined := strings.Join(dataLines, "\n")
		dataLines = nil
		var r RPCResponse
		if err := json.Unmarshal([]byte(joined), &r); err != nil {
			return nil, false
		}
		if wantID != "" && string(bytes.TrimSpace(r.ID)) == wantID {
			return &r, true
		}
		if r.ID != nil {
			fallback = &r
		}
		return nil, false
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if r, ok := flush(); ok {
				return *r, nil
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if r, ok := flush(); ok {
		return *r, nil
	}
	if fallback != nil {
		return *fallback, nil
	}
	return RPCResponse{}, errors.New("mcp sse response did not contain JSON-RPC payload")
}

type limitedRingBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (b *limitedRingBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

func (b *limitedRingBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}
