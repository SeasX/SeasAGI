package relay

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// errorType maps an HTTP status to the OpenAI-style error type so every data-plane
// endpoint answers with one contract: {"error": message, "type": ..., "code": ...} (S4).
func errorType(status int) string {
	switch {
	case status == http.StatusTooManyRequests:
		return "rate_limit_error"
	case status == http.StatusUnauthorized:
		return "authentication_error"
	case status >= 500:
		return "server_error"
	default:
		return "invalid_request_error"
	}
}

// WriteError emits the shared error envelope. extra entries are merged at the top level
// (e.g. trace_id for streaming probes, field/allowed for admission rejections).
func WriteError(c *gin.Context, status int, code, message string, extra map[string]any) {
	body := gin.H{
		"error": message,
		"type":  errorType(status),
		"code":  code,
	}
	for k, v := range extra {
		body[k] = v
	}
	c.JSON(status, body)
}
