package admin

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

// resetSessionAttempts clears the login rate-limit counters so tests do not affect each other.
func resetSessionAttempts() {
	sessionAttemptsMu.Lock()
	sessionAttempts = map[string]*sessionAttempt{}
	sessionAttemptsMu.Unlock()
}

// stubRandFailAfter replaces the random source: the first successCalls calls succeed, later ones return an error.
func stubRandFailAfter(t *testing.T, successCalls int) {
	t.Helper()
	prev := randRead
	calls := 0
	randRead = func(b []byte) (int, error) {
		calls++
		if calls > successCalls {
			return 0, fmt.Errorf("rand failure")
		}
		for i := range b {
			b[i] = byte(i)
		}
		return len(b), nil
	}
	t.Cleanup(func() { randRead = prev })
}

func TestAllowSessionAttemptRateLimitAndCleanup(t *testing.T) {
	resetSessionAttempts()
	t.Cleanup(resetSessionAttempts)

	for i := 0; i < sessionMaxAttemptsPerMinute; i++ {
		if !allowSessionAttempt("1.2.3.4") {
			t.Fatalf("attempt %d should be allowed", i+1)
		}
	}
	if allowSessionAttempt("1.2.3.4") {
		t.Fatal("expected rate limit after max attempts")
	}
	if !allowSessionAttempt("5.6.7.8") {
		t.Fatal("different IP should still be allowed")
	}

	// Expired entries should be reset
	sessionAttemptsMu.Lock()
	sessionAttempts["9.9.9.9"] = &sessionAttempt{count: sessionMaxAttemptsPerMinute, resetAt: time.Now().Add(-time.Minute)}
	sessionAttemptsMu.Unlock()
	if !allowSessionAttempt("9.9.9.9") {
		t.Fatal("expired entry should be reset")
	}

	// Purge expired entries once above the threshold
	big := make(map[string]*sessionAttempt, 4097)
	for i := 0; i < 4097; i++ {
		big[fmt.Sprintf("ip-%d", i)] = &sessionAttempt{count: 1, resetAt: time.Now().Add(-time.Minute)}
	}
	sessionAttemptsMu.Lock()
	sessionAttempts = big
	sessionAttemptsMu.Unlock()
	if !allowSessionAttempt("fresh") {
		t.Fatal("fresh IP should be allowed")
	}
	sessionAttemptsMu.Lock()
	remaining := len(sessionAttempts)
	sessionAttemptsMu.Unlock()
	if remaining > 2 {
		t.Fatalf("expected expired attempts cleaned up, remaining=%d", remaining)
	}
}

func TestCreateSessionMissingSecret(t *testing.T) {
	resetSessionAttempts()
	t.Cleanup(resetSessionAttempts)
	t.Setenv("ADMIN_SECRET", "")

	w := callAdminHandler(t, CreateSession, http.MethodPost, "/admin/session", `{"secret":"x"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
}

func TestCreateSessionInvalidJSON(t *testing.T) {
	resetSessionAttempts()
	t.Cleanup(resetSessionAttempts)
	t.Setenv("ADMIN_SECRET", "secret")

	w := callAdminHandler(t, CreateSession, http.MethodPost, "/admin/session", `{`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestCreateSessionTooManyAttempts(t *testing.T) {
	resetSessionAttempts()
	t.Cleanup(resetSessionAttempts)
	t.Setenv("ADMIN_SECRET", "secret")

	ip := "10.9.8.7"
	for i := 0; i < sessionMaxAttemptsPerMinute; i++ {
		allowSessionAttempt(ip)
	}

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/admin/session", strings.NewReader(`{"secret":"secret"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.RemoteAddr = ip + ":12345"
	CreateSession(c)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
}

func TestCreateSessionPersistError(t *testing.T) {
	resetSessionAttempts()
	t.Cleanup(resetSessionAttempts)
	t.Setenv("ADMIN_SECRET", "secret")
	// The bare database has no admin_sessions table, so INSERT fails
	useBareDB(t, "")

	w := callAdminHandler(t, CreateSession, http.MethodPost, "/admin/session", `{"secret":"secret"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
}

func TestCreateSessionRandomTokenError(t *testing.T) {
	resetSessionAttempts()
	t.Cleanup(resetSessionAttempts)
	initAdminHandlerDB(t)
	t.Setenv("ADMIN_SECRET", "secret")

	cases := []struct {
		name          string
		successBefore int
	}{
		{"first-token-fails", 0},
		{"second-token-fails", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubRandFailAfter(t, tc.successBefore)
			w := callAdminHandler(t, CreateSession, http.MethodPost, "/admin/session", `{"secret":"secret"}`)
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500", w.Code)
			}
		})
	}
}

func TestGetSessionNoCookieAndInvalid(t *testing.T) {
	db := initAdminHandlerDB(t)

	// No cookie
	w := callAdminHandler(t, GetSession, http.MethodGet, "/admin/session", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}

	// Invalid token
	gin.SetMode(gin.TestMode)
	w = httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/admin/session", nil)
	c.Request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "bogus"})
	GetSession(c)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}

	// Expired token
	expired := "expired-token"
	if _, err := db.Exec(`INSERT INTO admin_sessions (session_id, token_hash, admin_id, expires_at) VALUES (?, ?, 'admin', ?)`,
		"sid-expired", hashToken(expired), time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatalf("seed session failed: %v", err)
	}
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/admin/session", nil)
	c.Request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: expired})
	GetSession(c)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}

	// Valid token
	valid := "valid-token"
	if _, err := db.Exec(`INSERT INTO admin_sessions (session_id, token_hash, admin_id, expires_at) VALUES (?, ?, 'ops', ?)`,
		"sid-valid", hashToken(valid), time.Now().UTC().Add(time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatalf("seed session failed: %v", err)
	}
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/admin/session", nil)
	c.Request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: valid})
	GetSession(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"admin_id":"ops"`) {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestResolveSessionBranches(t *testing.T) {
	// Database not initialized
	prevDB := database.DB
	database.DB = nil
	if _, ok := resolveSession("x"); ok {
		database.DB = prevDB
		t.Fatal("expected false when database is nil")
	}
	database.DB = prevDB

	db := initAdminHandlerDB(t)
	if _, ok := resolveSession(""); ok {
		t.Fatal("empty token should not resolve")
	}

	// expires_at cannot be parsed
	if _, err := db.Exec(`INSERT INTO admin_sessions (session_id, token_hash, admin_id, expires_at) VALUES (?, ?, 'admin', ?)`,
		"sid-bad", hashToken("bad-time-token"), "not-a-time"); err != nil {
		t.Fatalf("seed session failed: %v", err)
	}
	if _, ok := resolveSession("bad-time-token"); ok {
		t.Fatal("malformed expires_at should not resolve")
	}

	// Already expired
	if _, err := db.Exec(`INSERT INTO admin_sessions (session_id, token_hash, admin_id, expires_at) VALUES (?, ?, 'admin', ?)`,
		"sid-old", hashToken("old-token"), time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatalf("seed session failed: %v", err)
	}
	if _, ok := resolveSession("old-token"); ok {
		t.Fatal("expired token should not resolve")
	}

	// Falls back to admin when admin_id is empty
	if _, err := db.Exec(`INSERT INTO admin_sessions (session_id, token_hash, admin_id, expires_at) VALUES (?, ?, '', ?)`,
		"sid-empty", hashToken("empty-admin-token"), time.Now().UTC().Add(time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatalf("seed session failed: %v", err)
	}
	if adminID, ok := resolveSession("empty-admin-token"); !ok || adminID != "admin" {
		t.Fatalf("expected admin fallback, got %q ok=%v", adminID, ok)
	}

	// Returns admin_id on the normal path
	if _, err := db.Exec(`INSERT INTO admin_sessions (session_id, token_hash, admin_id, expires_at) VALUES (?, ?, 'ops', ?)`,
		"sid-ops", hashToken("ops-token"), time.Now().UTC().Add(time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatalf("seed session failed: %v", err)
	}
	if adminID, ok := resolveSession("ops-token"); !ok || adminID != "ops" {
		t.Fatalf("expected ops, got %q ok=%v", adminID, ok)
	}
}

func TestRequestIsSecure(t *testing.T) {
	newCtx := func(tlsEnabled bool, forwardedProto string) *gin.Context {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		if tlsEnabled {
			c.Request.TLS = &tls.ConnectionState{}
		}
		if forwardedProto != "" {
			c.Request.Header.Set("X-Forwarded-Proto", forwardedProto)
		}
		return c
	}

	t.Run("release-mode", func(t *testing.T) {
		t.Setenv("GIN_MODE", "release")
		t.Setenv("SEASAGI_ENV", "")
		if !requestIsSecure(newCtx(false, "")) {
			t.Fatal("release mode must force secure")
		}
	})
	t.Run("production-env", func(t *testing.T) {
		t.Setenv("GIN_MODE", "test")
		t.Setenv("SEASAGI_ENV", "production")
		if !requestIsSecure(newCtx(false, "")) {
			t.Fatal("production env must force secure")
		}
	})
	t.Run("tls", func(t *testing.T) {
		t.Setenv("GIN_MODE", "test")
		t.Setenv("SEASAGI_ENV", "")
		if !requestIsSecure(newCtx(true, "")) {
			t.Fatal("TLS request must be secure")
		}
	})
	t.Run("forwarded-proto", func(t *testing.T) {
		t.Setenv("GIN_MODE", "test")
		t.Setenv("SEASAGI_ENV", "")
		if !requestIsSecure(newCtx(false, "HTTPS")) {
			t.Fatal("X-Forwarded-Proto https must be secure")
		}
	})
	t.Run("plain", func(t *testing.T) {
		t.Setenv("GIN_MODE", "test")
		t.Setenv("SEASAGI_ENV", "")
		if requestIsSecure(newCtx(false, "")) {
			t.Fatal("plain http should not be secure")
		}
	})
}
