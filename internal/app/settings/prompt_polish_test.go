package settings

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPromptPolishHandlerGetAndPut(t *testing.T) {
	router, svc := newAppearanceRouter(t)

	// Default returns GroupID 0.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/settings/prompt-polish", nil)
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want %d", rec.Code, http.StatusOK)
	}
	var got PromptPolish
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if got != DefaultPromptPolish() {
		t.Errorf("GET body = %+v, want %+v", got, DefaultPromptPolish())
	}

	// Put persists GroupID.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/settings/prompt-polish", strings.NewReader(`{"groupId":42}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	stored, err := svc.PromptPolish()
	if err != nil {
		t.Fatalf("PromptPolish: %v", err)
	}
	if stored.GroupID != 42 {
		t.Fatalf("stored GroupID = %d, want 42", stored.GroupID)
	}

	// Put 0 disables prompt polish.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/settings/prompt-polish", strings.NewReader(`{"groupId":0}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT 0 status = %d, want %d", rec.Code, http.StatusOK)
	}
	stored, err = svc.PromptPolish()
	if err != nil {
		t.Fatalf("PromptPolish: %v", err)
	}
	if stored.GroupID != 0 {
		t.Fatalf("stored GroupID = %d, want 0", stored.GroupID)
	}
}
