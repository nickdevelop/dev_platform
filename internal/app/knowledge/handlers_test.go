package knowledge

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func setupHandlerTest(t *testing.T) (*gin.Engine, *Service) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	svc, _, _ := newTestEnv(t)
	r := gin.New()
	svc.RegisterRoutes(r.Group("/api"))
	return r, svc
}

func doJSON(t *testing.T, r http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode json: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestHandlersCRUDAndDocsFlow(t *testing.T) {
	r, _ := setupHandlerTest(t)

	// Workspace
	w := doJSON(t, r, http.MethodGet, "/api/knowledge/workspace", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET workspace status = %d, body=%s", w.Code, w.Body.String())
	}

	// Create custom KB
	w = doJSON(t, r, http.MethodPost, "/api/knowledge/bases", CreateBaseInput{
		Slug:        "api-guides",
		Name:        "接口指南",
		Description: "REST API 规范",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("POST bases status = %d, body=%s", w.Code, w.Body.String())
	}

	// Create dir + doc
	w = doJSON(t, r, http.MethodPost, "/api/knowledge/bases/api-guides/dirs", CreateDirInput{Path: "v1"})
	if w.Code != http.StatusCreated {
		t.Fatalf("POST dirs status = %d, body=%s", w.Code, w.Body.String())
	}
	w = doJSON(t, r, http.MethodPut, "/api/knowledge/bases/api-guides/doc", SaveDocInput{
		Path:       "v1/intro.md",
		Content:    "# Intro\n",
		CreateOnly: true,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("PUT doc status = %d, body=%s", w.Code, w.Body.String())
	}

	// Read doc
	w = doJSON(t, r, http.MethodGet, "/api/knowledge/bases/api-guides/doc?path=v1/intro.md", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET doc status = %d, body=%s", w.Code, w.Body.String())
	}

	// Rename & move to inbox
	w = doJSON(t, r, http.MethodPost, "/api/knowledge/nodes/rename", RenameNodeInput{
		KBSlug:  "api-guides",
		OldPath: "v1/intro.md",
		NewName: "overview.md",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("POST rename status = %d, body=%s", w.Code, w.Body.String())
	}
	w = doJSON(t, r, http.MethodPost, "/api/knowledge/nodes/move", MoveNodeInput{
		SourceKBSlug: "api-guides",
		SourcePath:   "v1/overview.md",
		TargetKBSlug: InboxSlug,
		TargetDir:    "",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("POST move status = %d, body=%s", w.Code, w.Body.String())
	}

	// Delete inbox forbidden
	w = doJSON(t, r, http.MethodDelete, "/api/knowledge/bases/inbox", nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("DELETE inbox status = %d, want 403", w.Code)
	}

	// Delete node and custom KB
	w = doJSON(t, r, http.MethodDelete, "/api/knowledge/bases/inbox/nodes?path=overview.md", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE node status = %d, body=%s", w.Code, w.Body.String())
	}
	w = doJSON(t, r, http.MethodDelete, "/api/knowledge/bases/api-guides", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE base status = %d, body=%s", w.Code, w.Body.String())
	}
}
