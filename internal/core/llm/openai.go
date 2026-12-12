// Package llm provides provider-neutral OpenAI-compatible HTTP helpers
// shared by internal domain services (chat, memory, modelprobe).
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"devplatform/internal/core/textutil"
)

var (
	// ErrInvalidBaseURL reports a base URL that is not an absolute http(s) URL.
	ErrInvalidBaseURL = errors.New("llm: invalid base url")
	// ErrUpstreamUnreachable reports a transport or read failure against upstream.
	ErrUpstreamUnreachable = errors.New("llm: upstream unreachable")
	// ErrUpstreamError reports a non-2xx upstream HTTP response.
	ErrUpstreamError = errors.New("llm: upstream error")
)

// ValidateBaseURL trims trailing slashes and ensures raw is an absolute http(s) URL.
func ValidateBaseURL(raw string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("%w: %q", ErrInvalidBaseURL, RedactSecret(raw, ""))
	}
	return base, nil
}

// NewPostRequest constructs an OpenAI-compatible HTTP JSON POST request with
// optional Bearer authorization and Accept header.
func NewPostRequest(ctx context.Context, baseURL, apiKey, endpoint string, body []byte, accept string) (*http.Request, error) {
	base, err := ValidateBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidBaseURL, RedactSecret(err.Error(), apiKey))
	}
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	return req, nil
}

// PostJSON encodes payload as JSON, executes a POST against {baseURL}{endpoint},
// enforces 2xx HTTP status, and returns the bounded response bytes.
func PostJSON(ctx context.Context, client *http.Client, baseURL, apiKey, endpoint string, payload any, maxResponseBytes int64) ([]byte, error) {
	if client == nil {
		client = http.DefaultClient
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("llm: encode request: %w", err)
	}
	req, err := NewPostRequest(ctx, baseURL, apiKey, endpoint, raw, "application/json")
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstreamUnreachable, RedactSecret(err.Error(), apiKey))
	}
	defer resp.Body.Close()

	if maxResponseBytes <= 0 {
		maxResponseBytes = 2 << 20
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: read response: %v", ErrUpstreamUnreachable, RedactSecret(err.Error(), apiKey))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		excerpt := strings.TrimSpace(string(body))
		if len(excerpt) > 500 {
			excerpt = excerpt[:500]
		}
		if excerpt == "" {
			excerpt = http.StatusText(resp.StatusCode)
		}
		return nil, fmt.Errorf("%w: status %d: %s", ErrUpstreamError, resp.StatusCode, RedactSecret(excerpt, apiKey))
	}
	return body, nil
}

// RedactSecret scrubs an explicit apiKey plus standard secret patterns from s.
func RedactSecret(s, apiKey string) string {
	if apiKey != "" {
		s = strings.ReplaceAll(s, apiKey, "[REDACTED]")
	}
	return textutil.RedactSecrets(s)
}
