package memory

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRespondMemoryErrorEnvelopeAndRedaction(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"not found", ErrMemoryNotFound, http.StatusNotFound, "memory_not_found"},
		{"invalid memory", ErrInvalidMemory, http.StatusBadRequest, "invalid_request"},
		{"invalid policy", ErrInvalidPolicy, http.StatusBadRequest, "invalid_request"},
		{"internal redacted", errors.New("secret-sql-error"), http.StatusInternalServerError, "internal_error"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			respondMemoryError(c, tc.err)

			if !c.IsAborted() {
				t.Fatal("expected Gin context to be aborted via httpx")
			}
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			var body struct {
				Error   string `json:"error"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if body.Error != tc.wantCode {
				t.Fatalf("error code = %q, want %q", body.Error, tc.wantCode)
			}
			if tc.wantCode == "internal_error" && strings.Contains(rec.Body.String(), "secret-sql-error") {
				t.Fatalf("internal error detail leaked to client: %s", rec.Body.String())
			}
		})
	}
}
