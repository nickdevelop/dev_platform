package httpx

import (
	"strconv"

	"github.com/gin-gonic/gin"
)

// ErrorResponse is the standard JSON error envelope across all platform API handlers.
type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message,omitempty"`
}

// RespondError aborts the Gin handler chain and writes a JSON error envelope.
func RespondError(c *gin.Context, status int, code string) {
	c.AbortWithStatusJSON(status, ErrorResponse{Error: code})
}

// RespondErrorWithMessage aborts the Gin handler chain with an error code and detail message.
func RespondErrorWithMessage(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, ErrorResponse{Error: code, Message: message})
}

// ParseUintParam parses a positive unsigned integer path parameter from c.
// When invalid or zero, it writes a 400 response with errorCode and returns (0, false).
func ParseUintParam(c *gin.Context, paramName, errorCode string) (uint, bool) {
	val, err := strconv.ParseUint(c.Param(paramName), 10, 64)
	if err != nil || val == 0 {
		RespondError(c, 400, errorCode)
		return 0, false
	}
	return uint(val), true
}
