package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"devplatform/internal/app/database"
	"devplatform/internal/app/secrets"
	"devplatform/internal/core/platform"
	"devplatform/internal/core/platform/fake"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&database.TerminalServer{}, &database.Setting{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func setupTestService(t *testing.T, ptySupported bool) (*Service, *secrets.Store) {
	t.Helper()
	db := setupTestDB(t)
	repo := NewRepository(db)
	tempDir := t.TempDir()
	secretStore, err := secrets.NewStore(filepath.Join(tempDir, "data"))
	if err != nil {
		t.Fatalf("create secret store: %v", err)
	}
	p := fake.New(fake.WithPTYSupported(ptySupported))
	service := NewService(repo, secretStore, p)
	return service, secretStore
}

func TestTerminalStatus(t *testing.T) {
	srvSupported, _ := setupTestService(t, true)
	status := srvSupported.Status()
	if !status.Supported {
		t.Errorf("expected supported to be true")
	}

	srvUnsupported, _ := setupTestService(t, false)
	statusUnsup := srvUnsupported.Status()
	if statusUnsup.Supported {
		t.Errorf("expected supported to be false")
	}
}

func TestLocalServerIncludedByDefault(t *testing.T) {
	srv, _ := setupTestService(t, true)
	ctx := context.Background()

	servers, err := srv.ListServers(ctx)
	if err != nil {
		t.Fatalf("list servers: %v", err)
	}
	if len(servers) != 1 {
		t.Fatalf("expected 1 server (local), got %d", len(servers))
	}
	if servers[0].ID != 0 || !servers[0].IsLocal {
		t.Errorf("expected local server with ID 0, got %+v", servers[0])
	}
}

func TestServerCRUD(t *testing.T) {
	srv, secretStore := setupTestService(t, true)
	ctx := context.Background()

	// 1. Create a third-party server
	created, err := srv.CreateServer(ctx, CreateServerRequest{
		Name:     "Test Server",
		Host:     "192.168.1.100",
		Port:     2222,
		Username: "ubuntu",
		AuthType: "password",
		Secret:   "secret-pass-123",
	})
	if err != nil {
		t.Fatalf("create server: %v", err)
	}
	if created.ID == 0 {
		t.Errorf("expected positive ID, got %d", created.ID)
	}
	if created.Name != "Test Server" || created.Host != "192.168.1.100" || created.Port != 2222 {
		t.Errorf("unexpected created server fields: %+v", created)
	}
	if !created.HasSecret {
		t.Errorf("expected has_secret to be true")
	}

	// 2. List servers should contain local and the created server
	list, err := srv.ListServers(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 servers, got %d", len(list))
	}

	// 3. Update server
	updated, err := srv.UpdateServer(ctx, created.ID, UpdateServerRequest{
		Name:     "Updated Server",
		Host:     "192.168.1.101",
		Port:     22,
		Username: "root",
		AuthType: "key",
		Secret:   "new-key-content",
	})
	if err != nil {
		t.Fatalf("update server: %v", err)
	}
	if updated.Name != "Updated Server" || updated.Host != "192.168.1.101" {
		t.Errorf("updated fields mismatch: %+v", updated)
	}

	// Verify secret update in secrets store
	srvRecord, err := srv.repo.Get(ctx, created.ID)
	if err != nil || srvRecord == nil {
		t.Fatalf("get record: %v", err)
	}
	secretVal, err := secretStore.Get(ctx, srvRecord.SecretRef)
	if err != nil {
		t.Fatalf("get secret: %v", err)
	}
	if secretVal != "new-key-content" {
		t.Errorf("expected secret 'new-key-content', got %q", secretVal)
	}

	// 4. Local server immutability
	_, err = srv.UpdateServer(ctx, 0, UpdateServerRequest{
		Name:     "Hacked Local",
		Host:     "localhost",
		Username: "root",
		AuthType: "password",
	})
	if err == nil {
		t.Errorf("expected error when updating local server")
	}

	err = srv.DeleteServer(ctx, 0)
	if err == nil {
		t.Errorf("expected error when deleting local server")
	}

	// 5. Delete third-party server
	err = srv.DeleteServer(ctx, created.ID)
	if err != nil {
		t.Fatalf("delete server: %v", err)
	}

	afterDelete, err := srv.ListServers(ctx)
	if err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	if len(afterDelete) != 1 {
		t.Fatalf("expected 1 server after delete, got %d", len(afterDelete))
	}
}

func TestCheckSameOrigin(t *testing.T) {
	cases := []struct {
		name   string
		origin string
		host   string
		want   bool
	}{
		{
			name:   "empty origin allows non-browser clients",
			origin: "",
			host:   "localhost:8080",
			want:   true,
		},
		{
			name:   "matching origin and host",
			origin: "http://localhost:8080",
			host:   "localhost:8080",
			want:   true,
		},
		{
			name:   "matching origin https and host",
			origin: "https://dev.example.com",
			host:   "dev.example.com",
			want:   true,
		},
		{
			name:   "cross-site origin blocked",
			origin: "http://evil.com",
			host:   "localhost:8080",
			want:   false,
		},
		{
			name:   "subdomain cross-origin blocked",
			origin: "http://attacker.example.com",
			host:   "example.com",
			want:   false,
		},
		{
			name:   "port mismatch blocked",
			origin: "http://localhost:9090",
			host:   "localhost:8080",
			want:   false,
		},
		{
			name:   "malformed origin blocked",
			origin: "://invalid-url",
			host:   "localhost:8080",
			want:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, "/api/terminal/ws/0", nil)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if got := checkSameOrigin(req); got != tc.want {
				t.Errorf("checkSameOrigin(origin=%q, host=%q) = %v; want %v", tc.origin, tc.host, got, tc.want)
			}
		})
	}
}

func TestLocalSessionCwd(t *testing.T) {
	tempDir := t.TempDir()
	validDir := filepath.Join(tempDir, "workspace")
	if err := os.Mkdir(validDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	var capturedCmd *exec.Cmd
	p := fake.New(fake.WithPTYSupported(true))
	p.PTY().(*fake.PTY).StartFunc = func(cmd *exec.Cmd, rows, cols uint16) (platform.PTYSession, error) {
		capturedCmd = cmd
		return nil, nil
	}

	db := setupTestDB(t)
	repo := NewRepository(db)
	secretStore, _ := secrets.NewStore(filepath.Join(tempDir, "data"))
	service := NewService(repo, secretStore, p)
	ctx := context.Background()

	// 1. Connect with valid directory
	_, err := service.Connect(ctx, 0, 24, 80, validDir)
	if err != nil {
		t.Fatalf("connect valid dir: %v", err)
	}
	if capturedCmd == nil || capturedCmd.Dir != validDir {
		t.Errorf("expected cmd.Dir to be %q, got %q", validDir, capturedCmd.Dir)
	}

	// 2. Connect with non-existent directory
	capturedCmd = nil
	nonExistentDir := filepath.Join(tempDir, "not-exist")
	_, err = service.Connect(ctx, 0, 24, 80, nonExistentDir)
	if err != nil {
		t.Fatalf("connect non-existent dir: %v", err)
	}
	if capturedCmd == nil || capturedCmd.Dir != "" {
		t.Errorf("expected cmd.Dir to be empty for non-existent dir, got %q", capturedCmd.Dir)
	}
}

func TestLocalShellConfigAndScan(t *testing.T) {
	tempDir := t.TempDir()
	db := setupTestDB(t)
	repo := NewRepository(db)
	secretStore, _ := secrets.NewStore(filepath.Join(tempDir, "data"))

	fakeShellPath := filepath.Join(tempDir, "fake-bash")
	if err := os.WriteFile(fakeShellPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write fake shell: %v", err)
	}

	p := fake.New(fake.WithPTYSupported(true))
	p.PTY().(*fake.PTY).ShellsValue = []platform.ShellInfo{
		{ID: "git-bash", Name: "Git Bash", Path: fakeShellPath, Args: []string{"--login", "-i"}, IsRecommended: true},
	}
	p.PTY().(*fake.PTY).DefaultShellPath = fakeShellPath
	p.PTY().(*fake.PTY).DefaultShellArgs = []string{"--login", "-i"}

	service := NewService(repo, secretStore, p)
	ctx := context.Background()

	// 1. Scan shells
	shells := service.ScanShells()
	if len(shells) != 1 || shells[0].ID != "git-bash" {
		t.Fatalf("unexpected scanned shells: %+v", shells)
	}

	// 2. Initial effective shell should be default
	initialDTO, err := service.GetEffectiveLocalShell(ctx)
	if err != nil {
		t.Fatalf("get effective shell: %v", err)
	}
	if initialDTO.Path != fakeShellPath || initialDTO.IsCustom {
		t.Errorf("expected default shell not custom, got %+v", initialDTO)
	}

	// 3. Update to custom shell
	updated, err := service.UpdateLocalShell(ctx, UpdateLocalShellRequest{
		Path: fakeShellPath,
		Args: []string{"-custom"},
	})
	if err != nil {
		t.Fatalf("update local shell: %v", err)
	}
	if !updated.IsCustom || len(updated.Args) != 1 || updated.Args[0] != "-custom" {
		t.Errorf("unexpected updated shell: %+v", updated)
	}

	// 4. Validate non-existent path
	if err := service.ValidateShellPath(filepath.Join(tempDir, "not-exist-shell")); err == nil {
		t.Errorf("expected error for non-existent shell path")
	}

	// 5. Reset local shell
	resetDTO, err := service.ResetLocalShell(ctx)
	if err != nil {
		t.Fatalf("reset local shell: %v", err)
	}
	if resetDTO.IsCustom {
		t.Errorf("expected is_custom false after reset, got %+v", resetDTO)
	}
}

func TestTerminalConfig(t *testing.T) {
	srv, _ := setupTestService(t, true)
	ctx := context.Background()

	// 1. Initial config should be empty font family (platform default)
	cfg, err := srv.GetTerminalConfig(ctx)
	if err != nil {
		t.Fatalf("get terminal config: %v", err)
	}
	if cfg.FontFamily != "" {
		t.Errorf("expected empty font family initially, got %q", cfg.FontFamily)
	}

	// 2. Update font family
	updated, err := srv.UpdateTerminalConfig(ctx, UpdateTerminalConfigRequest{
		FontFamily: "JetBrains Mono",
	})
	if err != nil {
		t.Fatalf("update terminal config: %v", err)
	}
	if updated.FontFamily != "JetBrains Mono" {
		t.Errorf("expected JetBrains Mono, got %q", updated.FontFamily)
	}

	// 3. Get should reflect saved font family
	cfg, err = srv.GetTerminalConfig(ctx)
	if err != nil {
		t.Fatalf("get terminal config after update: %v", err)
	}
	if cfg.FontFamily != "JetBrains Mono" {
		t.Errorf("expected JetBrains Mono, got %q", cfg.FontFamily)
	}

	// 4. Reset config should clear font family
	resetCfg, err := srv.ResetTerminalConfig(ctx)
	if err != nil {
		t.Fatalf("reset terminal config: %v", err)
	}
	if resetCfg.FontFamily != "" {
		t.Errorf("expected empty font family after reset, got %q", resetCfg.FontFamily)
	}

	cfg, err = srv.GetTerminalConfig(ctx)
	if err != nil {
		t.Fatalf("get terminal config after reset: %v", err)
	}
	if cfg.FontFamily != "" {
		t.Errorf("expected empty font family after reset, got %q", cfg.FontFamily)
	}
}

func TestUpdateLocalShellReturnsUnifiedErrorEnvelope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupTestDB(t)
	store, err := secrets.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("secrets store: %v", err)
	}
	srv := NewService(NewRepository(db), store, fake.New())
	defer srv.Close()

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/terminal/local/shell",
		bytes.NewBufferString(`{"path":"/definitely/nonexistent/shell-bin-xyz"}`),
	)
	c.Request.Header.Set("Content-Type", "application/json")
	srv.handleUpdateLocalShell(c)

	if !c.IsAborted() {
		t.Fatal("expected Gin context to be aborted via httpx")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	var body struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body.Error != "invalid_shell_path" {
		t.Fatalf("error code = %q, want invalid_shell_path", body.Error)
	}
}
