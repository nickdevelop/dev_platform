package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRespondErrorAndParseUintParam(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/items/:id", func(c *gin.Context) {
		id, ok := ParseUintParam(c, "id", "invalid_id")
		if !ok {
			return
		}
		c.JSON(http.StatusOK, gin.H{"id": id})
	})
	r.GET("/err", func(c *gin.Context) {
		RespondError(c, http.StatusConflict, "conflict_code")
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/items/abc", nil))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_id"`) {
		t.Fatalf("unexpected bad param response: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/items/42", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `42`) {
		t.Fatalf("unexpected valid param response: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/err", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"conflict_code"`) {
		t.Fatalf("unexpected error response: %d %s", rec.Code, rec.Body.String())
	}
}
