package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"devplatform/internal/app/database"
	"devplatform/internal/core/agents"
)

func historyPageSession(t *testing.T) (*testEnv, Session) {
	t.Helper()
	env := newTestEnv(t)
	return env, createNativeSession(t, env, "native-page")
}

func TestHistoryPageInitializesOnceAndPagesFromDB(t *testing.T) {
	env, session := historyPageSession(t)
	observed := time.Now().UTC()

	env.fake.mu.Lock()
	env.fake.historyResult = agents.HistoryResult{
		Events: []agents.NormalizedEvent{
			{Type: agents.EventMessage, Timestamp: observed, Replayed: true, Message: &agents.MessagePayload{Role: "user", Text: "q1", Final: true}},
			{Type: agents.EventMessage, Timestamp: observed.Add(time.Second), Replayed: true, Message: &agents.MessagePayload{Role: "assistant", Text: "a1", Final: true}},
			{Type: agents.EventMessage, Timestamp: observed.Add(2 * time.Second), Replayed: true, Message: &agents.MessagePayload{Role: "user", Text: "q2", Final: true}},
			{Type: agents.EventMessage, Timestamp: observed.Add(3 * time.Second), Replayed: true, Message: &agents.MessagePayload{Role: "assistant", Text: "a2", Final: true}},
		},
	}
	env.fake.mu.Unlock()

	page1, err := env.svc.HistoryPage(context.Background(), env.projectID, session.ID, HistoryOptions{
		Limit:         2,
		IncludeImages: false,
	})
	if err != nil {
		t.Fatalf("HistoryPage page1: %v", err)
	}
	if len(page1.Events) != 2 || !page1.HasMore || page1.NextCursor == "" {
		t.Fatalf("page1 = %+v, want 2 events with HasMore and NextCursor", page1)
	}
	if page1.Events[0].Message.Text != "q2" || page1.Events[1].Message.Text != "a2" {
		t.Fatalf("page1 texts = [%s, %s], want [q2, a2]", page1.Events[0].Message.Text, page1.Events[1].Message.Text)
	}

	// Second page must come from DB without calling adapter.ListHistory again.
	page2, err := env.svc.HistoryPage(context.Background(), env.projectID, session.ID, HistoryOptions{
		Limit:         2,
		Before:        page1.NextCursor,
		IncludeImages: false,
	})
	if err != nil {
		t.Fatalf("HistoryPage page2: %v", err)
	}
	if len(page2.Events) != 2 || page2.HasMore {
		t.Fatalf("page2 = %+v, want 2 events and HasMore=false", page2)
	}
	if page2.Events[0].Message.Text != "q1" || page2.Events[1].Message.Text != "a1" {
		t.Fatalf("page2 texts = [%s, %s], want [q1, a1]", page2.Events[0].Message.Text, page2.Events[1].Message.Text)
	}

	env.fake.mu.Lock()
	defer env.fake.mu.Unlock()
	if len(env.fake.historyReqs) != 1 {
		t.Errorf("adapter saw %d ListHistory calls, want exactly 1 (DB-first after init)", len(env.fake.historyReqs))
	}
}

func TestHistoryPageRejectsCursorWithoutLimit(t *testing.T) {
	env, session := historyPageSession(t)

	if _, err := env.svc.HistoryPage(context.Background(), env.projectID, session.ID, HistoryOptions{Before: "12"}); err == nil {
		t.Fatal("HistoryPage accepted a cursor without a limit")
	}
}

func TestHistoryHandlerParsesPagingQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	env, session := historyPageSession(t)
	router := gin.New()
	env.svc.RegisterRoutes(router)
	observed := time.Now().UTC()

	env.fake.mu.Lock()
	env.fake.historyResult = agents.HistoryResult{
		Events: []agents.NormalizedEvent{
			{Type: agents.EventMessage, Timestamp: observed, Replayed: true, Message: &agents.MessagePayload{Role: "user", Text: "q1", Final: true}},
			{Type: agents.EventMessage, Timestamp: observed.Add(time.Second), Replayed: true, Message: &agents.MessagePayload{Role: "assistant", Text: "a1", Final: true}},
			{Type: agents.EventMessage, Timestamp: observed.Add(2 * time.Second), Replayed: true, Message: &agents.MessagePayload{Role: "user", Text: "q2", Final: true}},
			{Type: agents.EventMessage, Timestamp: observed.Add(3 * time.Second), Replayed: true, Message: &agents.MessagePayload{Role: "assistant", Text: "a2", Final: true}},
		},
	}
	env.fake.mu.Unlock()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf(
		"/projects/%d/sessions/%s/history?limit=2&includeImages=false",
		env.projectID, session.ID,
	), nil)
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Events     []agents.NormalizedEvent `json:"events"`
		Truncated  bool                     `json:"truncated"`
		HasMore    bool                     `json:"hasMore"`
		NextCursor string                   `json:"nextCursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(payload.Events) != 2 || !payload.HasMore || payload.NextCursor != "2" {
		t.Fatalf("payload = %+v, want 2 events with hasMore and nextCursor=2", payload)
	}

	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, fmt.Sprintf(
		"/projects/%d/sessions/%s/history?limit=2&before=%s&includeImages=false",
		env.projectID, session.ID, payload.NextCursor,
	), nil)
	router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("page2 status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	var payload2 struct {
		Events  []agents.NormalizedEvent `json:"events"`
		HasMore bool                     `json:"hasMore"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &payload2); err != nil {
		t.Fatalf("decode page2: %v", err)
	}
	if len(payload2.Events) != 2 || payload2.HasMore {
		t.Fatalf("payload2 = %+v, want 2 older events with hasMore=false", payload2)
	}
}

func TestHistoryHandlerRejectsInvalidPaging(t *testing.T) {
	gin.SetMode(gin.TestMode)
	env, session := historyPageSession(t)
	router := gin.New()
	env.svc.RegisterRoutes(router)

	for _, query := range []string{
		"?limit=abc",
		"?limit=-1",
		"?before=12",
		"?limit=10&before=" + strings.Repeat("a", 64),
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf(
			"/projects/%d/sessions/%s/history%s", env.projectID, session.ID, query,
		), nil)
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("query %q status = %d, want 400", query, rec.Code)
		}
	}
}

func TestHistoryHandlerMapsInvalidCursor(t *testing.T) {
	gin.SetMode(gin.TestMode)
	env, session := historyPageSession(t)
	router := gin.New()
	env.svc.RegisterRoutes(router)

	env.fake.mu.Lock()
	env.fake.historyErr = agents.ErrInvalidHistoryCursor
	env.fake.mu.Unlock()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf(
		"/projects/%d/sessions/%s/history?limit=10&before=99",
		env.projectID, session.ID,
	), nil)
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload["error"] != "invalid_history_cursor" {
		t.Errorf("error = %q, want invalid_history_cursor", payload["error"])
	}
}

func TestHistoryPageRewritesImagesToURLs(t *testing.T) {
	env, session := historyPageSession(t)
	env.fake.mu.Lock()
	env.fake.historyResult = agents.HistoryResult{Events: []agents.NormalizedEvent{{
		Type:      agents.EventMessage,
		Timestamp: time.Now().UTC(),
		Message: &agents.MessagePayload{
			Role:  "user",
			Text:  "看图",
			Final: true,
			Images: []agents.ImageAttachment{{
				ID:        "msg_1:1",
				Name:      "chart.png",
				MediaType: "image/png",
				Data:      "aGVsbG8=",
			}},
		},
	}}}
	env.fake.mu.Unlock()

	history, err := env.svc.HistoryPage(context.Background(), env.projectID, session.ID, HistoryOptions{
		Limit:         20,
		IncludeImages: false,
	})
	if err != nil {
		t.Fatalf("HistoryPage: %v", err)
	}
	image := history.Events[0].Message.Images[0]
	if image.Data != "" {
		t.Errorf("Data = %q, want it stripped for lazy loading", image.Data)
	}
	if !strings.Contains(image.URL, "/history/images/") || !strings.Contains(image.URL, "msg_1:1") {
		t.Errorf("URL = %q, want the history image endpoint", image.URL)
	}
}

func TestHistoryPageKeepsUnsupportedImageFormatsInline(t *testing.T) {
	env, session := historyPageSession(t)
	env.fake.mu.Lock()
	env.fake.historyResult = agents.HistoryResult{Events: []agents.NormalizedEvent{{
		Type:      agents.EventMessage,
		Timestamp: time.Now().UTC(),
		Message: &agents.MessagePayload{
			Role: "user", Text: "看图", Final: true,
			Images: []agents.ImageAttachment{{ID: "svg", MediaType: "image/svg+xml", Data: "PHN2Zy8+"}},
		},
	}}}
	env.fake.mu.Unlock()

	history, err := env.svc.HistoryPage(context.Background(), env.projectID, session.ID, HistoryOptions{
		IncludeImages: false,
	})
	if err != nil {
		t.Fatalf("HistoryPage: %v", err)
	}
	image := history.Events[0].Message.Images[0]
	if image.Data == "" || image.URL != "" {
		t.Errorf("image = %+v, want unsupported format kept inline", image)
	}
}

func TestHistoryPageKeepsInlineImagesWhenRequested(t *testing.T) {
	env, session := historyPageSession(t)
	env.fake.mu.Lock()
	env.fake.historyResult = agents.HistoryResult{Events: []agents.NormalizedEvent{{
		Type:      agents.EventMessage,
		Timestamp: time.Now().UTC(),
		Message: &agents.MessagePayload{
			Role: "user", Text: "看图", Final: true,
			Images: []agents.ImageAttachment{{ID: "i1", MediaType: "image/png", Data: "aGVsbG8="}},
		},
	}}}
	env.fake.mu.Unlock()

	history, err := env.svc.HistoryPage(context.Background(), env.projectID, session.ID, HistoryOptions{
		IncludeImages: true,
	})
	if err != nil {
		t.Fatalf("HistoryPage: %v", err)
	}
	image := history.Events[0].Message.Images[0]
	if image.Data != "aGVsbG8=" || image.URL != "" {
		t.Errorf("image = %+v, want inline data and no URL", image)
	}
}

func TestHistoryHandlerServesImage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	env, session := historyPageSession(t)
	router := gin.New()
	env.svc.RegisterRoutes(router)

	env.fake.mu.Lock()
	env.fake.historyImage = agents.ImageAttachment{
		ID: "msg_1:1", MediaType: "image/png", Data: "cG5nLWJ5dGVz",
	}
	env.fake.mu.Unlock()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf(
		"/projects/%d/sessions/%s/history/images/msg_1:1", env.projectID, session.ID,
	), nil)
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := rec.Body.String(); got != "png-bytes" {
		t.Errorf("body = %q, want decoded image bytes", got)
	}

	env.fake.mu.Lock()
	defer env.fake.mu.Unlock()
	if len(env.fake.historyImageReqs) != 1 {
		t.Fatalf("adapter saw %d image requests, want 1", len(env.fake.historyImageReqs))
	}
	request := env.fake.historyImageReqs[0]
	if request.Directory != env.projectDir || request.SessionID != "native-page" || request.ImageID != "msg_1:1" {
		t.Errorf("image request = %+v", request)
	}
}

func TestHistoryHandlerMapsImageErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	env, session := historyPageSession(t)
	router := gin.New()
	env.svc.RegisterRoutes(router)

	env.fake.mu.Lock()
	env.fake.historyImageErr = agents.ErrHistoryImageNotFound
	env.fake.mu.Unlock()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf(
		"/projects/%d/sessions/%s/history/images/missing", env.projectID, session.ID,
	), nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}

	env.fake.mu.Lock()
	env.fake.historyImageErr = nil
	env.fake.historyImage = agents.ImageAttachment{ID: "i", MediaType: "image/svg+xml", Data: "PHN2Zy8+"}
	env.fake.mu.Unlock()

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, fmt.Sprintf(
		"/projects/%d/sessions/%s/history/images/i", env.projectID, session.ID,
	), nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("svg status = %d, want 415", rec.Code)
	}
}

// TestHistoryPageLeavesTheActivityTimestampAlone verifies replaying a session's
// history is viewing, not interacting. The workbench sorts sessions by
// updated_at, and an adapter may stamp its transcript at read time at worst
// (agy used to close a replayed turn with time.Now), so a replay must never
// move that column: otherwise every visited session jumps to the top.
func TestHistoryPageLeavesTheActivityTimestampAlone(t *testing.T) {
	env, session := historyPageSession(t)

	past := time.Now().UTC().Add(-72 * time.Hour).Truncate(time.Second)
	if err := env.db.Model(&database.AgentSession{}).Where("id = ?", session.ID).
		Update("updated_at", past).Error; err != nil {
		t.Fatalf("age session: %v", err)
	}

	env.fake.mu.Lock()
	env.fake.historyResult = agents.HistoryResult{Events: historyEvents(time.Now().UTC(), "回放")}
	env.fake.mu.Unlock()

	if _, err := env.svc.HistoryPage(context.Background(), env.projectID, session.ID, HistoryOptions{Limit: 200}); err != nil {
		t.Fatalf("HistoryPage: %v", err)
	}

	var row database.AgentSession
	if err := env.db.First(&row, "id = ?", session.ID).Error; err != nil {
		t.Fatalf("load row: %v", err)
	}
	if !row.UpdatedAt.Equal(past) {
		t.Errorf("persisted updated_at = %v after replaying history, want preserved %v: viewing is not activity", row.UpdatedAt, past)
	}
}
