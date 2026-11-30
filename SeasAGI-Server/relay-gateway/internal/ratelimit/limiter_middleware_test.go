package ratelimit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// newLimitedRouter 构造一个带身份注入与限流中间件的路由。
func newLimitedRouter(l *Limiter, userID, deviceID string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api", func(c *gin.Context) {
		if userID != "" {
			c.Set("user_id", userID)
		}
		if deviceID != "" {
			c.Set("device_id", deviceID)
		}
	}, l.Middleware(), func(c *gin.Context) { c.Status(http.StatusOK) })
	return r
}

func TestMiddlewareLimitsByUser(t *testing.T) {
	l := NewLimiter(2)
	r := newLimitedRouter(l, "u1", "")

	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("request %d should be allowed, got %d", i+1, w.Code)
		}
	}

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api", nil))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", w.Code)
	}
	var body struct {
		Type       string `json:"type"`
		LimitedKey string `json:"limited_key"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Type != "rate_limit_error" || body.LimitedKey != "user:u1" {
		t.Fatalf("unexpected error body: %+v", body)
	}
}

func TestMiddlewareLimitsByDevice(t *testing.T) {
	l := NewLimiter(1)
	r := newLimitedRouter(l, "", "d1")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("first request should be allowed, got %d", w.Code)
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api", nil))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "device:d1") {
		t.Fatalf("expected device key in body, got %s", w.Body.String())
	}
}

func TestMiddlewareFallsBackToClientIP(t *testing.T) {
	l := NewLimiter(1)
	r := newLimitedRouter(l, "", "")

	req := httptest.NewRequest(http.MethodGet, "/api", nil)
	req.RemoteAddr = "203.0.113.9:1234"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("first request should be allowed, got %d", w.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api", nil)
	req.RemoteAddr = "203.0.113.9:5678"
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "ip:203.0.113.9") {
		t.Fatalf("expected ip key in body, got %s", w.Body.String())
	}
}

// CleanupLoop 必须真实启动 ticker 并清理超过 5 分钟的桶。
func TestCleanupLoopRemovesStaleBucket(t *testing.T) {
	l := NewLimiter(60)
	l.allow("stale")

	l.mu.Lock()
	l.buckets["stale"].lastTime = time.Now().Add(-6 * time.Minute)
	l.mu.Unlock()

	go l.CleanupLoop(5 * time.Millisecond)

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		_, ok := l.buckets["stale"]
		l.mu.Unlock()
		if !ok {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("stale bucket was not removed by CleanupLoop")
}
