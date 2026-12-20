package mcp

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRespondMCPErrorEnvelopeAndRedaction(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
		wantLeak   bool
	}{
		{"not found", ErrServerNotFound, http.StatusNotFound, "mcp_server_not_found", false},
		{"conflict", ErrServerConflict, http.StatusConflict, "mcp_server_conflict", false},
		{"tool conflict", ErrToolConflict, http.StatusConflict, "mcp_tool_conflict", false},
		{"invalid server", ErrInvalidServer, http.StatusBadRequest, "invalid_request", false},
		{"invalid tool", ErrInvalidTool, http.StatusBadRequest, "invalid_tool_config", false},
		{"tool not found", ErrToolNotFound, http.StatusNotFound, "mcp_tool_not_found", false},
		{"unsupported", ErrUnsupported, http.StatusBadRequest, "unsupported_capability", false},
		{"internal redacted", errors.New("secret-db-dsn-detail"), http.StatusInternalServerError, "internal_error", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			respondMCPError(c, tc.err)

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
			if tc.wantCode == "internal_error" && strings.Contains(rec.Body.String(), "secret-db-dsn-detail") {
				t.Fatalf("internal error detail leaked to client: %s", rec.Body.String())
			}
		})
	}
}
