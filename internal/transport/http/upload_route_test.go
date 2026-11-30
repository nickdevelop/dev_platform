package http

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"devplatform/internal/app/auth"
)

// TestFileUploadRouteAcceptsLargeBody pins the project file upload route to the
// large file request-body cap (1 GiB) instead of the generic 1 MiB API cap.
// A file payload larger than 1 MiB must reach the project upload handler (which
// then reports project_not_found for an unlisted project) rather than being
// truncated by http.MaxBytesReader and returning 400 invalid_upload_payload.
func TestFileUploadRouteAcceptsLargeBody(t *testing.T) {
	fixture := newRouterFixture(t)

	// Create a multipart form with a 2 MiB file (comfortably above generic 1 MiB cap).
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "large_asset.bin")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}

	largeContent := strings.Repeat("X", 2<<20)
	if _, err := part.Write([]byte(largeContent)); err != nil {
		t.Fatalf("write form file content: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req, err := http.NewRequest(http.MethodPost, fixture.base+"/api/projects/999/files/upload", body)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-CSRF-Token", fixture.csrf)

	resp, err := fixture.client.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want %d (body parsed before project lookup)", resp.StatusCode, http.StatusNotFound)
	}

	var envelope struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		t.Fatalf("decode error envelope: %v", err)
	}
	if envelope.Error == "invalid_upload_payload" {
		t.Fatalf("file body was rejected by generic request-body cap before reaching project handler")
	}
	if envelope.Error != "project_not_found" {
		t.Fatalf("unexpected error response: %q, want 'project_not_found'", envelope.Error)
	}
}

// TestFileUploadExtendsServerReadDeadline ensures an active chunked upload
// taking longer than a tight http.Server.ReadTimeout still completes because
// handleFileUpload advances the per-chunk read deadline.
func TestFileUploadExtendsServerReadDeadline(t *testing.T) {
	deps := newFullDependencies(t)
	if err := deps.Auth.SetPassword(fixturePassword); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	router := NewRouter(deps)

	// Build a server with a very short ReadTimeout (150ms) and WriteTimeout (150ms),
	// matching the production pattern in cmd/platform/main.go at smaller scale.
	srv := httptest.NewUnstartedServer(router)
	srv.Config.ReadTimeout = 150 * time.Millisecond
	srv.Config.WriteTimeout = 150 * time.Millisecond
	srv.Start()
	defer srv.Close()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New: %v", err)
	}
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	csrf := loginClient(t, client, srv.URL)

	// Build multipart payload streamed in 3 slow chunks (~90ms apart = ~270ms > 150ms ReadTimeout).
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", "slow.txt")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	_, _ = part.Write([]byte(strings.Repeat("A", 4096)))
	_ = mw.Close()
	payload := buf.Bytes()

	pr, pw := io.Pipe()
	go func() {
		defer pw.Close()
		third := len(payload) / 3
		_, _ = pw.Write(payload[:third])
		time.Sleep(90 * time.Millisecond)
		_, _ = pw.Write(payload[third : 2*third])
		time.Sleep(90 * time.Millisecond)
		_, _ = pw.Write(payload[2*third:])
	}()

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/projects/999/files/upload", pr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set(auth.CSRFHeaderName, csrf)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("slow chunked upload failed against short ReadTimeout: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (project_not_found after full body read)", resp.StatusCode)
	}
}
