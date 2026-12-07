package settings

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"devplatform/internal/core/agents"
)

func agentReq(t *testing.T, router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	return rec
}

func TestAgentHandlerListAndToggle(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no agent binaries on PATH
	router, _ := newAppearanceRouter(t)

	rec := agentReq(t, router, http.MethodGet, "/api/agents", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Agents []struct {
			Backend    string `json:"backend"`
			Enabled    bool   `json:"enabled"`
			Path       string `json:"path"`
			PathSource string `json:"pathSource"`
			Available  bool   `json:"available"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Agents) != 3 {
		t.Fatalf("agents = %+v, want all backends", list.Agents)
	}
	for _, agent := range list.Agents {
		if !agent.Enabled || agent.PathSource != "none" || agent.Available {
			t.Errorf("agent = %+v, want enabled and unavailable", agent)
		}
	}

	disable := agentReq(t, router, http.MethodPut, "/api/agents/pi", `{"enabled":false}`)
	if disable.Code != http.StatusOK {
		t.Fatalf("disable status = %d, body %s", disable.Code, disable.Body.String())
	}
	var updated struct {
		Enabled bool `json:"enabled"`
	}
	_ = json.Unmarshal(disable.Body.Bytes(), &updated)
	if updated.Enabled {
		t.Error("pi should be disabled after PUT")
	}
}

func TestAgentHandlerRejectsUnknownBackend(t *testing.T) {
	router, _ := newAppearanceRouter(t)
	rec := agentReq(t, router, http.MethodPut, "/api/agents/nope", `{"enabled":false}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("unknown backend status = %d, want 400", rec.Code)
	}
}

func TestAgentHandlerManualPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	router, _ := newAppearanceRouter(t)

	dir := t.TempDir()
	binary := filepath.Join(dir, "my-pi")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write binary: %v", err)
	}

	ok := agentReq(t, router, http.MethodPut, "/api/agents/pi/path", `{"path":"`+binary+`"}`)
	if ok.Code != http.StatusOK {
		t.Fatalf("set path status = %d, body %s", ok.Code, ok.Body.String())
	}
	var dto struct {
		Path       string `json:"path"`
		PathSource string `json:"pathSource"`
		Available  bool   `json:"available"`
	}
	_ = json.Unmarshal(ok.Body.Bytes(), &dto)
	if dto.Path != binary || dto.PathSource != "manual" || !dto.Available {
		t.Errorf("dto = %+v, want manual available path %q", dto, binary)
	}

	missing := agentReq(t, router, http.MethodPut, "/api/agents/pi/path", `{"path":"/definitely/not/here"}`)
	if missing.Code != http.StatusBadRequest {
		t.Errorf("missing path status = %d, want 400", missing.Code)
	}
}

func TestAgentHandlerDetectReportsVersion(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	router, _ := newAppearanceRouter(t)

	dir := t.TempDir()
	binary := filepath.Join(dir, "my-pi")
	script := "#!/bin/sh\necho \"pi 1.2.3\"\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	_ = agentReq(t, router, http.MethodPut, "/api/agents/pi/path", `{"path":"`+binary+`"}`)

	rec := agentReq(t, router, http.MethodPost, "/api/agents/pi/detect", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("detect status = %d, body %s", rec.Code, rec.Body.String())
	}
	var result struct {
		Status  string `json:"status"`
		Path    string `json:"path"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode detect: %v", err)
	}
	if result.Status != "ok" || result.Version != "1.2.3" || result.Path != binary {
		t.Errorf("detect result = %+v, want ok 1.2.3 at %q", result, binary)
	}

	// The detected version is persisted and shown by GET.
	get := agentReq(t, router, http.MethodGet, "/api/agents", "")
	if !strings.Contains(get.Body.String(), "1.2.3") {
		t.Errorf("GET body %s does not include the detected version", get.Body.String())
	}
}

func TestAgentHandlerSetMode(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	router, _ := newAppearanceRouter(t)

	// The list advertises pi's modes and no configured mode by default.
	list := agentReq(t, router, http.MethodGet, "/api/agents", "")
	var payload struct {
		Agents []struct {
			Backend string   `json:"backend"`
			Mode    string   `json:"mode"`
			Modes   []string `json:"modes"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	var piEntry struct {
		Mode  string
		Modes []string
	}
	for _, agent := range payload.Agents {
		if agent.Backend == "pi" {
			piEntry.Mode = agent.Mode
			piEntry.Modes = agent.Modes
		}
	}
	if piEntry.Mode != "" || len(piEntry.Modes) != 2 {
		t.Fatalf("pi agent = %+v, want empty mode and two choices", piEntry)
	}

	ok := agentReq(t, router, http.MethodPut, "/api/agents/pi/mode", `{"mode":"rpc"}`)
	if ok.Code != http.StatusOK {
		t.Fatalf("set mode status = %d, body %s", ok.Code, ok.Body.String())
	}
	if !strings.Contains(ok.Body.String(), `"mode":"rpc"`) {
		t.Errorf("set mode body = %s, want mode rpc", ok.Body.String())
	}

	bad := agentReq(t, router, http.MethodPut, "/api/agents/pi/mode", `{"mode":"warp"}`)
	if bad.Code != http.StatusBadRequest {
		t.Errorf("invalid mode status = %d, want 400", bad.Code)
	}

	// opencode has no modes, so any non-empty mode is refused.
	none := agentReq(t, router, http.MethodPut, "/api/agents/opencode-v2/mode", `{"mode":"rpc"}`)
	if none.Code != http.StatusBadRequest {
		t.Errorf("opencode mode status = %d, want 400", none.Code)
	}
}

func TestAgentHandlerSetIdleTimeout(t *testing.T) {
	router, svc := newAppearanceRouter(t)

	// List initially includes default idle timeout for deepseek
	list := agentReq(t, router, http.MethodGet, "/api/agents", "")
	if list.Code != http.StatusOK {
		t.Fatalf("get agents status = %d", list.Code)
	}
	var payload struct {
		Agents []struct {
			Backend            string `json:"backend"`
			IdleTimeoutMinutes int    `json:"idleTimeoutMinutes"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	var deepseekFound bool
	for _, a := range payload.Agents {
		if a.Backend == "deepseek" {
			deepseekFound = true
			if a.IdleTimeoutMinutes != 30 {
				t.Errorf("default deepseek IdleTimeoutMinutes = %d, want 30", a.IdleTimeoutMinutes)
			}
		}
	}
	if !deepseekFound {
		t.Fatal("deepseek backend not found in agents list")
	}

	// Update idle timeout for deepseek to 15 minutes
	res := agentReq(t, router, http.MethodPut, "/api/agents/deepseek/idle-timeout", `{"minutes":15}`)
	if res.Code != http.StatusOK {
		t.Fatalf("put idle-timeout status = %d, body %s", res.Code, res.Body.String())
	}
	var dto struct {
		IdleTimeoutMinutes int `json:"idleTimeoutMinutes"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &dto); err != nil {
		t.Fatalf("decode res: %v", err)
	}
	if dto.IdleTimeoutMinutes != 15 {
		t.Errorf("got IdleTimeoutMinutes = %d, want 15", dto.IdleTimeoutMinutes)
	}

	// Service method reflects the change
	duration := svc.AgentIdleTimeout(agents.BackendDeepSeek)
	if duration != 15*time.Minute {
		t.Errorf("svc.AgentIdleTimeout = %v, want 15m", duration)
	}
}

func TestAgentHandlerSetMaxTurnSteps(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := NewService(openTestDB(t), testCatalogWithBuiltin(t))
	router := gin.New()
	svc.RegisterRoutes(router.Group("/api"))

	// List initially includes default max turn steps for builtin
	list := agentReq(t, router, http.MethodGet, "/api/agents", "")
	if list.Code != http.StatusOK {
		t.Fatalf("get agents status = %d", list.Code)
	}
	var payload struct {
		Agents []struct {
			Backend             string `json:"backend"`
			MaxTurnSteps        int    `json:"maxTurnSteps"`
			DefaultMaxTurnSteps int    `json:"defaultMaxTurnSteps"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	var builtinFound bool
	for _, a := range payload.Agents {
		if a.Backend == "builtin" {
			builtinFound = true
			if a.DefaultMaxTurnSteps != 30 {
				t.Errorf("default builtin DefaultMaxTurnSteps = %d, want 30", a.DefaultMaxTurnSteps)
			}
		}
	}
	if !builtinFound {
		t.Fatal("builtin backend not found in agents list")
	}

	// Update max turn steps for builtin to 50
	res := agentReq(t, router, http.MethodPut, "/api/agents/builtin/max-turn-steps", `{"steps":50}`)
	if res.Code != http.StatusOK {
		t.Fatalf("put max-turn-steps status = %d, body %s", res.Code, res.Body.String())
	}
	var dto struct {
		MaxTurnSteps int `json:"maxTurnSteps"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &dto); err != nil {
		t.Fatalf("decode res: %v", err)
	}
	if dto.MaxTurnSteps != 50 {
		t.Errorf("got MaxTurnSteps = %d, want 50", dto.MaxTurnSteps)
	}
	if steps := svc.AgentMaxTurnSteps(agents.BackendBuiltin); steps != 50 {
		t.Errorf("svc.AgentMaxTurnSteps = %d, want 50", steps)
	}

	// Set to -1 (unlimited)
	res = agentReq(t, router, http.MethodPut, "/api/agents/builtin/max-turn-steps", `{"steps":-1}`)
	if res.Code != http.StatusOK {
		t.Fatalf("put max-turn-steps unlimited status = %d", res.Code)
	}
	if steps := svc.AgentMaxTurnSteps(agents.BackendBuiltin); steps != -1 {
		t.Errorf("svc.AgentMaxTurnSteps = %d, want -1", steps)
	}

	// Reject invalid steps (< -1)
	bad := agentReq(t, router, http.MethodPut, "/api/agents/builtin/max-turn-steps", `{"steps":-5}`)
	if bad.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for bad steps, got %d", bad.Code)
	}
}

func TestAgentHandlerSetHistoryMode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	catalog, err := agents.NewCatalog(agents.BackendDescriptor{
		ID:           agents.BackendAgy,
		Label:        "Antigravity",
		Binary:       "agy",
		HistoryModes: []string{"agy", "acp"},
	})
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	svc := NewService(openTestDB(t), catalog)
	router := gin.New()
	svc.RegisterRoutes(router.Group("/api"))

	res := agentReq(t, router, http.MethodPut, "/api/agents/agy/history-mode", `{"mode":"acp"}`)
	if res.Code != http.StatusOK {
		t.Fatalf("put history-mode status = %d, body %s", res.Code, res.Body.String())
	}
	var dto struct {
		HistoryMode  string   `json:"historyMode"`
		HistoryModes []string `json:"historyModes"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &dto); err != nil {
		t.Fatalf("decode res: %v", err)
	}
	if dto.HistoryMode != "acp" || len(dto.HistoryModes) != 2 {
		t.Fatalf("dto = %+v, want historyMode=acp and historyModes=[agy acp]", dto)
	}
	if got := svc.AgentHistoryMode(agents.BackendAgy); got != "acp" {
		t.Errorf("AgentHistoryMode = %q, want acp", got)
	}

	bad := agentReq(t, router, http.MethodPut, "/api/agents/agy/history-mode", `{"mode":"bogus"}`)
	if bad.Code != http.StatusBadRequest {
		t.Errorf("invalid history mode status = %d, want 400", bad.Code)
	}
}

