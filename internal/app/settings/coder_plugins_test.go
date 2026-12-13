package settings

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCoderPluginsCRUDAndHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := NewService(openTestDB(t), testCatalog(t))
	r := gin.New()
	svc.RegisterRoutes(r)

	// 1. Create plugin
	payload := map[string]any{
		"name":        "防假完成",
		"description": "交卷前自检",
		"enabled":     true,
		"beforeTurnEnd": map[string]any{
			"mode":   "prompt",
			"prompt": "确认是否已运行测试",
		},
		"afterToolCall": map[string]any{
			"mode":      "prompt",
			"prompt":    "检查引用",
			"toolNames": []string{"edit_file"},
		},
	}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/settings/engines/coder/plugins", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST expected 201, got %d: %s", w.Code, w.Body.String())
	}

	var created CoderPlugin
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Name != "防假完成" || !created.Enabled {
		t.Fatalf("unexpected created plugin: %+v", created)
	}

	// 2. List & Enabled filter
	list, err := svc.EnabledCoderPlugins()
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 enabled plugin, got %v (err=%v)", list, err)
	}

	// 3. Disable via PUT
	payload["enabled"] = false
	body, _ = json.Marshal(payload)
	req = httptest.NewRequest(http.MethodPut, "/settings/engines/coder/plugins/"+created.ID, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT expected 200, got %d: %s", w.Code, w.Body.String())
	}
	enabledAfter, _ := svc.EnabledCoderPlugins()
	if len(enabledAfter) != 0 {
		t.Fatalf("expected 0 enabled plugins after disable, got %d", len(enabledAfter))
	}

	// 4. Delete via DELETE
	req = httptest.NewRequest(http.MethodDelete, "/settings/engines/coder/plugins/"+created.ID, nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("DELETE expected 204, got %d", w.Code)
	}
	all, _ := svc.CoderPlugins()
	if len(all) != 0 {
		t.Fatalf("expected 0 plugins after delete, got %d", len(all))
	}
}
