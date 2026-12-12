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

	// Default returns Enabled=false, ModelID=0.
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

	// Put persists Enabled and ModelID.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/settings/prompt-polish", strings.NewReader(`{"enabled":true,"modelId":42}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	stored, err := svc.PromptPolish()
	if err != nil {
		t.Fatalf("PromptPolish: %v", err)
	}
	if !stored.Enabled || stored.ModelID != 42 {
		t.Fatalf("stored = %+v, want Enabled=true ModelID=42", stored)
	}

	// Put enabled=false disables prompt polish.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/settings/prompt-polish", strings.NewReader(`{"enabled":false,"modelId":42}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT disable status = %d, want %d", rec.Code, http.StatusOK)
	}
	stored, err = svc.PromptPolish()
	if err != nil {
		t.Fatalf("PromptPolish: %v", err)
	}
	if stored.Enabled || stored.ModelID != 42 {
		t.Fatalf("stored = %+v, want Enabled=false ModelID=42", stored)
	}
}

type fakePromptPolishModelAccessor struct {
	modelID uint
}

func (f *fakePromptPolishModelAccessor) GetPromptPolishModelID() (uint, error) {
	return f.modelID, nil
}

func (f *fakePromptPolishModelAccessor) SetPromptPolishModelID(modelID uint) error {
	f.modelID = modelID
	return nil
}

func TestPromptPolishLinksWithBuiltinAssistantModel(t *testing.T) {
	_, svc := newAppearanceRouter(t)
	accessor := &fakePromptPolishModelAccessor{modelID: 7}
	svc.SetPromptPolishModelAccessor(accessor)

	got, err := svc.PromptPolish()
	if err != nil {
		t.Fatalf("PromptPolish: %v", err)
	}
	if got.ModelID != 7 {
		t.Fatalf("got.ModelID = %d, want 7", got.ModelID)
	}

	if _, err := svc.SetPromptPolish(PromptPolish{Enabled: true, ModelID: 99}); err != nil {
		t.Fatalf("SetPromptPolish: %v", err)
	}
	if accessor.modelID != 99 {
		t.Fatalf("accessor.modelID = %d, want 99", accessor.modelID)
	}
}
