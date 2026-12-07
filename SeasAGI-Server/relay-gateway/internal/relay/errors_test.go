package relay

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// S4: all data-plane errors use one envelope: {"error","type","code"} (+ optional extras).
func TestWriteErrorContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)

	WriteError(c, http.StatusTooManyRequests, "rate_limited", "slow down", map[string]any{"trace_id": "trace-1"})

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["error"] != "slow down" {
		t.Errorf("error = %v", body["error"])
	}
	if body["type"] != "rate_limit_error" {
		t.Errorf("type = %v", body["type"])
	}
	if body["code"] != "rate_limited" {
		t.Errorf("code = %v", body["code"])
	}
	if body["trace_id"] != "trace-1" {
		t.Errorf("trace_id = %v", body["trace_id"])
	}
}
