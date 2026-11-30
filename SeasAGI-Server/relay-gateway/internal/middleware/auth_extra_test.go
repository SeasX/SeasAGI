package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/auth"
	"github.com/gin-gonic/gin"
)

// AuthRequired 的三种结局：缺少凭证、凭证无效、凭证有效。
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

// Logger 需要覆盖两个分支：沿用请求头中的 trace id，以及自行生成 trace id；
// 同时覆盖 request_model 取自 context 与 query 两种情况。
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

// Recovery 必须把 panic 转成 500，而不是让进程崩溃。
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
