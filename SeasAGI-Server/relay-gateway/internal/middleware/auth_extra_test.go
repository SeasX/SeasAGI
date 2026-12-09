package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/auth"
)

// S5: a configured RELAY_API_KEY is a long-lived credential that bypasses JWT expiry.
func TestAuthRequiredAcceptsRelayAPIKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", "middleware-test-secret")
	t.Setenv("RELAY_API_KEY", "long-lived-relay-key")

	r := gin.New()
	r.GET("/probe", AuthRequired(), func(c *gin.Context) {
		if c.GetString("user_id") != "api-key" {
			t.Errorf("user_id = %q", c.GetString("user_id"))
		}
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/probe", nil)
	req.Header.Set("x-api-key", "long-lived-relay-key")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for RELAY_API_KEY, got %d", w.Code)
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/probe", nil)
	req.Header.Set("Authorization", "Bearer wrong-key")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for a wrong key, got %d", w.Code)
	}
}

func TestAuthRequiredOutcomes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", "middleware-test-secret")

	build := func() (*gin.Engine, *map[string]string) {
		got := make(map[string]string)
		r := gin.New()
		r.GET("/probe", AuthRequired(), func(c *gin.Context) {
			got["user_id"] = c.GetString("user_id")
			got["channel_id"] = c.GetString("channel_id")
			got["tenant_id"] = c.GetString("tenant_id")
			c.Status(http.StatusOK)
		})
		return r, &got
	}

	t.Run("missing authorization header", func(t *testing.T) {
		r, _ := build()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/probe", nil))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", w.Code)
		}
	})

	t.Run("invalid token", func(t *testing.T) {
		r, _ := build()
		req := httptest.NewRequest(http.MethodGet, "/probe", nil)
		req.Header.Set("Authorization", "Bearer not-a-jwt")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", w.Code)
		}
	})

	t.Run("valid token populates context", func(t *testing.T) {
		token, err := auth.GenerateToken("user-9", "channel-9", "tenant-9")
		if err != nil {
			t.Fatalf("GenerateToken: %v", err)
		}
		r, got := build()
		req := httptest.NewRequest(http.MethodGet, "/probe", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		if (*got)["user_id"] != "user-9" || (*got)["channel_id"] != "channel-9" || (*got)["tenant_id"] != "tenant-9" {
			t.Fatalf("unexpected context values: %+v", *got)
		}
	})
}

// Logger must cover two branches: reusing the trace id from the request header, and generating its own trace id;
// it also covers request_model taken from the context and from the query string.
func TestLoggerTraceAndModel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("reuses incoming trace id and context model", func(t *testing.T) {
		r := gin.New()
		r.Use(Logger())
		r.GET("/logs", func(c *gin.Context) {
			c.Set("request_model", "ctx-model")
			c.Status(http.StatusOK)
		})
		req := httptest.NewRequest(http.MethodGet, "/logs?model=query-model", nil)
		req.Header.Set("X-Trace-Id", "trace-from-client")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if got := w.Header().Get("X-Trace-Id"); got != "trace-from-client" {
			t.Fatalf("X-Trace-Id = %q, want trace-from-client", got)
		}
	})

	t.Run("generates trace id and falls back to query model", func(t *testing.T) {
		r := gin.New()
		r.Use(Logger())
		r.GET("/logs", func(c *gin.Context) { c.Status(http.StatusOK) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/logs?model=query-model", nil))
		if got := w.Header().Get("X-Trace-Id"); got == "" {
			t.Fatal("expected generated X-Trace-Id header")
		}
	})
}

// Recovery must turn a panic into a 500 instead of crashing the process.
func TestRecoveryReturns500(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Recovery())
	r.GET("/boom", func(c *gin.Context) { panic("boom") })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/boom", nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 after panic, got %d", w.Code)
	}
}
