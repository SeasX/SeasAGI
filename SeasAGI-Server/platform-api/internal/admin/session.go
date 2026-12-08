package admin

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

const (
	// sessionCookieName is the admin console session cookie name; it is HttpOnly and unreadable by frontend JS.
	sessionCookieName = "seasagi_admin_session"
	// adminSessionTTL is the short-lived session validity; after expiry the ADMIN_SECRET must be used to log in again.
	adminSessionTTL = 12 * time.Hour
	// Login brute-force protection: at most 10 attempts per IP per minute.
	sessionMaxAttemptsPerMinute = 10
)

var (
	sessionAttemptsMu sync.Mutex
	sessionAttempts   = map[string]*sessionAttempt{}
	// randRead is the random source for session tokens; tests can replace it to simulate failures.
	randRead = rand.Read
)

type sessionAttempt struct {
	count   int
	resetAt time.Time
}

// allowSessionAttempt is an in-process rate limiter, replacing the auth.RateLimiter / audit modules the enterprise edition depends on.
// The community edition is a single-process self-hosted form, so rate limiting does not need to be shared across instances; counters reset on restart without affecting security.
func allowSessionAttempt(ip string) bool {
	sessionAttemptsMu.Lock()
	defer sessionAttemptsMu.Unlock()

	now := time.Now()
	if len(sessionAttempts) > 4096 {
		for k, a := range sessionAttempts {
			if now.After(a.resetAt) {
				delete(sessionAttempts, k)
			}
		}
	}
	a := sessionAttempts[ip]
	if a == nil || now.After(a.resetAt) {
		sessionAttempts[ip] = &sessionAttempt{count: 1, resetAt: now.Add(time.Minute)}
		return true
	}
	if a.count >= sessionMaxAttemptsPerMinute {
		return false
	}
	a.count++
	return true
}

// CreateSession exchanges ADMIN_SECRET for a short-lived session.
// The session token is only written to an HttpOnly Cookie, so the frontend no longer keeps the long-lived admin secret in sessionStorage.
func CreateSession(c *gin.Context) {
	adminSecret := strings.TrimSpace(os.Getenv("ADMIN_SECRET"))
	if adminSecret == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "admin secret is not configured"})
		return
	}
	if !allowSessionAttempt(c.ClientIP()) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many login attempts"})
		return
	}

	var req struct {
		Secret string `json:"secret"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	secret := strings.TrimSpace(req.Secret)
	if secret == "" || subtle.ConstantTimeCompare([]byte(secret), []byte(adminSecret)) != 1 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid admin secret"})
		return
	}

	token, err := randomToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create session"})
		return
	}
	sessionID, err := randomToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create session"})
		return
	}
	expiresAt := time.Now().UTC().Add(adminSessionTTL)
	// Clean up expired sessions along the way to prevent the table from growing unbounded with logins (triggered only at login, so overhead is negligible).
	_, _ = database.DB.Exec(
		`DELETE FROM admin_sessions WHERE expires_at < ?`, time.Now().UTC().Format(time.RFC3339),
	)
	// The database stores only the token digest, so a leaked database file cannot be used to replay sessions directly.
	if _, err := database.DB.Exec(
		`INSERT INTO admin_sessions (session_id, token_hash, admin_id, expires_at) VALUES (?, ?, ?, ?)`,
		sessionID, hashToken(token), "admin", expiresAt.Format(time.RFC3339),
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create session"})
		return
	}

	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie(sessionCookieName, token, int(adminSessionTTL.Seconds()), "/", "", requestIsSecure(c), true)
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"expires_at": expiresAt.Format(time.RFC3339)}})
}

// GetSession lets the frontend confirm login state on mount; invalid or expired sessions always return 401.
func GetSession(c *gin.Context) {
	token, err := c.Cookie(sessionCookieName)
	if err != nil || token == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "admin authentication required"})
		return
	}
	adminID, ok := resolveSession(token)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "admin authentication required"})
		return
	}
	var expiresAt string
	if err := database.DB.QueryRow(
		`SELECT expires_at FROM admin_sessions WHERE token_hash = ?`, hashToken(token),
	).Scan(&expiresAt); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "admin authentication required"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"admin_id": adminID, "expires_at": expiresAt}})
}

// DeleteSession logs out the current session and clears the Cookie.
func DeleteSession(c *gin.Context) {
	if token, err := c.Cookie(sessionCookieName); err == nil && token != "" {
		_, _ = database.DB.Exec(`DELETE FROM admin_sessions WHERE token_hash = ?`, hashToken(token))
	}
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie(sessionCookieName, "", -1, "/", "", requestIsSecure(c), true)
	c.JSON(http.StatusOK, gin.H{"message": "logged out"})
}

// resolveSession verifies the session token digest and validity period, cleaning up expired records along the way.
func resolveSession(token string) (string, bool) {
	if token == "" || database.DB == nil {
		return "", false
	}
	var adminID, expiresAt string
	err := database.DB.QueryRow(
		`SELECT admin_id, expires_at FROM admin_sessions WHERE token_hash = ?`, hashToken(token),
	).Scan(&adminID, &expiresAt)
	if err != nil {
		return "", false
	}
	expires, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil || time.Now().UTC().After(expires) {
		_, _ = database.DB.Exec(`DELETE FROM admin_sessions WHERE token_hash = ?`, hashToken(token))
		return "", false
	}
	if adminID == "" {
		adminID = "admin"
	}
	return adminID, true
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := randRead(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// requestIsSecure determines whether the request arrived via TLS, for the Cookie's Secure flag.
// Production mode always forces Secure, to avoid the Cookie being sent in plaintext when reverse-proxy headers are missing.
func requestIsSecure(c *gin.Context) bool {
	if os.Getenv("GIN_MODE") == "release" || os.Getenv("SEASAGI_ENV") == "production" {
		return true
	}
	if c.Request.TLS != nil {
		return true
	}
	return strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")
}
