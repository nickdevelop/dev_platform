package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"devplatform/internal/app/database"
	"devplatform/internal/core/agents"
)

func TestListRecentFiltersSystemAndTaskAndPrioritizesActive(t *testing.T) {
	env := newTestEnv(t)

	// Create a second visible project and a system project.
	proj2 := database.Project{Name: "payments-api", Path: t.TempDir()}
	if err := env.db.Create(&proj2).Error; err != nil {
		t.Fatalf("create proj2: %v", err)
	}
	sysProj := database.Project{Name: "knowledge-root", Path: t.TempDir(), SystemKey: "knowledge"}
	if err := env.db.Create(&sysProj).Error; err != nil {
		t.Fatalf("create sysProj: %v", err)
	}

	now := time.Now().UTC()
	rows := []database.AgentSession{
		{
			ID: "ses-old-idle", ProjectID: env.projectID, Kind: "agent",
			Backend: string(agents.BackendPi), InstanceID: env.instanceID, NativeSessionID: "nat-old-idle",
			Title: "Older idle", Status: "disconnected",
			CreatedAt: now.Add(-3 * time.Hour), UpdatedAt: now.Add(-3 * time.Hour),
		},
		{
			ID: "ses-newer-idle", ProjectID: proj2.ID, Kind: "agent",
			Backend: string(agents.BackendPi), InstanceID: "inst-2", NativeSessionID: "nat-newer-idle",
			Title: "Newer idle", Status: "disconnected",
			CreatedAt: now.Add(-1 * time.Hour), UpdatedAt: now.Add(-1 * time.Hour),
		},
		{
			ID: "ses-running", ProjectID: env.projectID, Kind: "agent",
			Backend: string(agents.BackendPi), InstanceID: env.instanceID, NativeSessionID: "nat-running",
			Title: "Running older", Status: "active",
			CreatedAt: now.Add(-5 * time.Hour), UpdatedAt: now.Add(-5 * time.Hour),
		},
		{
			ID: "ses-task", ProjectID: env.projectID, Kind: "agent",
			Backend: string(agents.BackendPi), InstanceID: env.instanceID, NativeSessionID: "nat-task",
			Title: "Task run", Status: "disconnected",
			CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-10 * time.Minute),
		},
		{
			ID: "ses-sys", ProjectID: sysProj.ID, Kind: "agent",
			Backend: string(agents.BackendPi), InstanceID: "inst-sys", NativeSessionID: "nat-sys",
			Title: "KB organizer", Status: "disconnected",
			CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute),
		},
	}
	for _, r := range rows {
		if err := env.db.Create(&r).Error; err != nil {
			t.Fatalf("create session %s: %v", r.ID, err)
		}
	}

	env.svc.SetTaskSessionIDsProvider(func() ([]string, error) {
		return []string{"ses-task"}, nil
	})
	env.svc.turnTracker.SetWithInstance(agents.BackendPi, "nat-running", env.instanceID, TurnRunning)

	items, total, err := env.svc.ListRecent(context.Background(), 20, true)
	if err != nil {
		t.Fatalf("ListRecent: %v", err)
	}
	if total != 3 || len(items) != 3 {
		t.Fatalf("expected 3 items (filtered task & system), got total=%d len=%d", total, len(items))
	}
	if items[0].ID != "ses-running" || items[0].Turn != TurnRunning {
		t.Fatalf("expected running session pinned first, got %+v", items[0])
	}
	if items[1].ID != "ses-newer-idle" || items[1].ProjectName != "payments-api" {
		t.Fatalf("expected newer idle second with projectName, got %+v", items[1])
	}
	if items[2].ID != "ses-old-idle" {
		t.Fatalf("expected older idle third, got %+v", items[2])
	}
}

func TestHandleListRecentRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	env := newTestEnv(t)
	router := gin.New()
	env.svc.RegisterRoutes(router)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sessions/recent?limit=10&includeRunning=true", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /sessions/recent status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload recentSessionListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if payload.Sessions == nil {
		t.Fatal("expected non-nil sessions array")
	}

	badRec := httptest.NewRecorder()
	router.ServeHTTP(badRec, httptest.NewRequest(http.MethodGet, "/sessions/recent?limit=abc", nil))
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad limit, got %d", badRec.Code)
	}
}
