package cmd

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

// In production mode "*" must be rejected (the old implementation defaulted to `*`, which let any site read cross-origin).
func TestBuildCORSPolicyRejectsWildcardInProduction(t *testing.T) {
	if _, err := buildCORSPolicy("*", true); err == nil {
		t.Fatal("expected wildcard to be rejected in production mode")
	}
}

// When unset, only loopback origins are allowed by default; the wildcard is not stored as an allowlist entry.
func TestBuildCORSPolicyDefaultsToLoopback(t *testing.T) {
	policy, err := buildCORSPolicy("*", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if policy.origins["*"] {
		t.Fatal("wildcard must not be stored as an allowed origin")
	}
	if !policy.allows("http://localhost:5173") || !policy.allows("http://127.0.0.1:8318") {
		t.Fatal("loopback origins should be allowed by default")
	}
	if policy.allows("https://evil.example.com") {
		t.Fatal("non-loopback origin must not be allowed")
	}
}

// An explicit allowlist uses exact matching.
func TestBuildCORSPolicyUsesExplicitWhitelist(t *testing.T) {
	policy, err := buildCORSPolicy("https://console.example.com", true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !policy.allows("https://console.example.com") {
		t.Fatal("explicit origin should be allowed")
	}
	if policy.allows("http://localhost:5173") {
		t.Fatal("loopback fallback must be disabled when explicit whitelist is configured")
	}
}

// The middleware only emits CORS headers for allowlisted origins.
func TestCORSMiddlewareAllowsOnlyWhitelistedOrigin(t *testing.T) {
	t.Setenv("SEASAGI_ALLOW_DEV_SECRETS", "1")
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://console.example.com")

	router := gin.New()
	router.Use(corsMiddleware())
	router.GET("/healthz", func(c *gin.Context) { c.String(200, "ok") })

	allowed := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/healthz", nil)
	req.Header.Set("Origin", "https://console.example.com")
	router.ServeHTTP(allowed, req)
	if got := allowed.Header().Get("Access-Control-Allow-Origin"); got != "https://console.example.com" {
		t.Fatalf("allow origin = %q", got)
	}

	denied := httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/healthz", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	router.ServeHTTP(denied, req)
	if got := denied.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("unexpected allow origin: %q", got)
	}
}

// The entry point returns 413 immediately when the body exceeds the limit.
func TestBodyLimitMiddlewareRejectsOversizedBody(t *testing.T) {
	router := gin.New()
	router.Use(bodyLimitMiddleware(8))
	router.POST("/relay/chat/completions", func(c *gin.Context) { c.String(200, "ok") })

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/relay/chat/completions", strings.NewReader("0123456789"))
	router.ServeHTTP(recorder, req)

	if recorder.Code != 413 {
		t.Fatalf("status = %d, want 413", recorder.Code)
	}
}
