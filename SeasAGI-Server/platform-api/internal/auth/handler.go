package auth

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/i18n"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/logging"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

// Login/register rate limiting: in-memory token buckets (in-process), to mitigate online brute force and weak-password registration.
var (
	loginLimiter    = newAttemptLimiter(10, time.Minute)
	registerLimiter = newAttemptLimiter(5, time.Hour)
)

// attemptLimiter is a simple fixed-window rate limiter that counts by key (IP or account).
type attemptLimiter struct {
	mu      sync.Mutex
	entries map[string]*attemptEntry
	limit   int
	window  time.Duration
}

type attemptEntry struct {
	count   int
	resetAt time.Time
}

func newAttemptLimiter(limit int, window time.Duration) *attemptLimiter {
	return &attemptLimiter{entries: make(map[string]*attemptEntry), limit: limit, window: window}
}

// Allow accumulates one access within the window and returns false once the threshold is exceeded.
func (l *attemptLimiter) Allow(key string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.entries[key]
	if !ok || now.After(entry.resetAt) {
		l.entries[key] = &attemptEntry{count: 1, resetAt: now.Add(l.window)}
		l.cleanupLocked(now)
		return true
	}
	if entry.count >= l.limit {
		return false
	}
	entry.count++
	return true
}

// cleanupLocked removes expired entries when there are too many, preventing unbounded memory growth.
func (l *attemptLimiter) cleanupLocked(now time.Time) {
	if len(l.entries) < 1024 {
		return
	}
	for k, e := range l.entries {
		if now.After(e.resetAt) {
			delete(l.entries, k)
		}
	}
}

// validatePasswordStrength enforces the minimum length and complexity (must contain both letters and digits).
func validatePasswordStrength(password string) error {
	if len(password) < 8 {
		return fmt.Errorf("password must be at least 8 characters")
	}
	if len(password) > 128 {
		return fmt.Errorf("password must be at most 128 characters")
	}
	var hasLetter, hasDigit bool
	for _, r := range password {
		switch {
		case unicode.IsLetter(r):
			hasLetter = true
		case unicode.IsDigit(r):
			hasDigit = true
		}
	}
	if !hasLetter || !hasDigit {
		return fmt.Errorf("password must contain both letters and digits")
	}
	return nil
}

type LoginRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required"`
}

type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
}

type Claims struct {
	UserID   string `json:"user_id"`
	Email    string `json:"email"`
	TenantID string `json:"tenant_id,omitempty"`
	// TokenVersion is compared against users.token_version to immediately invalidate already-issued tokens after logout.
	TokenVersion int `json:"token_version,omitempty"`
	jwt.RegisteredClaims
}

// lookupTenantID reads the user's tenant from the database, for writing into the signed claim when issuing tokens.
// relay-gateway does not share platform-api's database, so tenant identity can only come from the
// server-signed tenant_id, not from client request headers. Issuance is not blocked when the database is unavailable;
// the claim is left empty and Middleware falls back to the database value.
func lookupTenantID(userID string) string {
	if database.DB == nil || userID == "" {
		return ""
	}
	var tenantID string
	if err := database.DB.QueryRow(
		`SELECT COALESCE(tenant_id, '') FROM users WHERE user_id = ?`, userID,
	).Scan(&tenantID); err != nil {
		return ""
	}
	return tenantID
}

// lookupTokenVersion reads the user's current token version. It is incremented on logout, immediately invalidating old tokens,
// allowing leaked access/refresh tokens to be revoked without maintaining a blacklist (P1-9).
func lookupTokenVersion(userID string) int {
	if database.DB == nil || userID == "" {
		return 0
	}
	var version int
	if err := database.DB.QueryRow(
		`SELECT COALESCE(token_version, 0) FROM users WHERE user_id = ?`, userID,
	).Scan(&version); err != nil {
		return 0
	}
	return version
}

func Login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Rate limit by both IP and account, to avoid bypass through a single dimension.
	if !loginLimiter.Allow("ip:"+c.ClientIP()) || !loginLimiter.Allow("account:"+strings.ToLower(req.Email)) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many login attempts, please try again later"})
		return
	}

	userID, hashedPassword, err := findUserByEmail(req.Email)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": i18n.TFromContext(c, "auth.invalidCredentials")})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(hashedPassword), []byte(req.Password)); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": i18n.TFromContext(c, "auth.invalidCredentials")})
		return
	}

	accessToken, err := generateAccessToken(userID, req.Email)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": i18n.TFromContext(c, "auth.tokenGenerationFailed")})
		return
	}

	refreshToken, err := generateRefreshToken(userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": i18n.TFromContext(c, "auth.tokenGenerationFailed")})
		return
	}

	c.JSON(http.StatusOK, TokenResponse{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresIn:    86400,
	})
}

func Register(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if !registerLimiter.Allow("ip:" + c.ClientIP()) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many registration attempts, please try again later"})
		return
	}

	if err := validatePasswordStrength(req.Password); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "password hashing failed"})
		return
	}

	userID, err := createUser(req.Email, string(hashedPassword))
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}

	accessToken, err := generateAccessToken(userID, req.Email)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": i18n.TFromContext(c, "auth.tokenGenerationFailed")})
		return
	}

	refreshToken, err := generateRefreshToken(userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": i18n.TFromContext(c, "auth.tokenGenerationFailed")})
		return
	}

	c.JSON(http.StatusCreated, TokenResponse{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresIn:    86400,
	})
}

func RefreshToken(c *gin.Context) {
	var req struct {
		RefreshToken string `json:"refresh_token" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// The refresh token must be strictly validated with the refresh secret, to avoid passing validation with an empty secret when it is not configured.
	claims, err := validateTokenWithSecret(req.RefreshToken, getJWTRefreshSecret())
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": i18n.TFromContext(c, "auth.invalidToken")})
		return
	}

	// After logout token_version is incremented, so the old refresh token is likewise immediately invalidated.
	if database.DB != nil && claims.TokenVersion != lookupTokenVersion(claims.UserID) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "token revoked"})
		return
	}

	accessToken, err := generateAccessToken(claims.UserID, claims.Email)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": i18n.TFromContext(c, "auth.tokenGenerationFailed")})
		return
	}

	c.JSON(http.StatusOK, gin.H{"access_token": accessToken, "expires_in": 86400})
}

// Logout increments users.token_version, invalidating all access/refresh tokens already issued to that user.
func Logout(c *gin.Context) {
	userID := c.GetString("user_id")
	if userID == "" || database.DB == nil {
		c.JSON(http.StatusOK, gin.H{"message": "logged out"})
		return
	}
	if _, err := database.DB.Exec(
		`UPDATE users SET token_version = COALESCE(token_version, 0) + 1, updated_at = CURRENT_TIMESTAMP WHERE user_id = ?`,
		userID,
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to revoke tokens"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "logged out", "tokens_revoked": true})
}

func Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": i18n.TFromContext(c, "auth.invalidToken")})
			c.Abort()
			return
		}

		tokenString := strings.TrimPrefix(authHeader, "Bearer ")
		claims, err := validateToken(tokenString)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": i18n.TFromContext(c, "auth.invalidToken")})
			c.Abort()
			return
		}

		c.Set("user_id", claims.UserID)
		c.Set("email", claims.Email)
		c.Set("device_id", c.GetHeader("X-Device-Id"))

		// Tenant identity prefers the database (authoritative data held by this process); when the database is
		// unavailable, fall back to the tenant_id in the signed token. Request headers such as X-Tenant-Id are never trusted under any circumstances.
		tenantID := claims.TenantID
		if database.DB != nil {
			var dbTenantID string
			var tokenVersion int
			err = database.DB.QueryRow(
				`SELECT COALESCE(tenant_id, ''), COALESCE(token_version, 0) FROM users WHERE user_id = ?`,
				claims.UserID,
			).Scan(&dbTenantID, &tokenVersion)
			if err == nil {
				// After the user has logged out (version incremented), the old token is immediately invalidated.
				if tokenVersion != claims.TokenVersion {
					c.JSON(http.StatusUnauthorized, gin.H{"error": "token revoked"})
					c.Abort()
					return
				}
				if dbTenantID != "" {
					tenantID = dbTenantID
				}
			}
		}
		if tenantID != "" {
			c.Set("tenant_id", tenantID)
		}

		c.Next()
	}
}

func getJWTSecret() string {
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		logging.Fatal("JWT_SECRET environment variable is required. Set it in production!")
	}
	return secret
}

func getJWTRefreshSecret() string {
	secret := os.Getenv("JWT_REFRESH_SECRET")
	if secret == "" {
		logging.Fatal("JWT_REFRESH_SECRET environment variable is required. Set it in production!")
	}
	return secret
}

// jwtTTL reads an hours-based TTL env var, falling back to defaultHours when unset/invalid (S5).
func jwtTTL(envName string, defaultHours int) time.Duration {
	raw := strings.TrimSpace(os.Getenv(envName))
	if raw == "" {
		return time.Duration(defaultHours) * time.Hour
	}
	hours, err := strconv.Atoi(raw)
	if err != nil || hours <= 0 {
		return time.Duration(defaultHours) * time.Hour
	}
	return time.Duration(hours) * time.Hour
}

func generateAccessToken(userID, email string) (string, error) {
	secret := getJWTSecret()
	claims := Claims{
		UserID:       userID,
		Email:        email,
		TenantID:     lookupTenantID(userID),
		TokenVersion: lookupTokenVersion(userID),
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(jwtTTL("JWT_ACCESS_TTL_HOURS", 24))),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

func generateRefreshToken(userID string) (string, error) {
	secret := getJWTRefreshSecret()
	claims := Claims{
		UserID:       userID,
		TenantID:     lookupTenantID(userID),
		TokenVersion: lookupTokenVersion(userID),
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(jwtTTL("JWT_REFRESH_TTL_HOURS", 7*24))),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

func validateToken(tokenString string) (*Claims, error) {
	secret := getJWTSecret()
	return validateTokenWithSecret(tokenString, secret)
}

func validateTokenWithSecret(tokenString, secret string) (*Claims, error) {
	if secret == "" {
		return nil, fmt.Errorf("jwt secret is not configured")
	}
	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		return []byte(secret), nil
	}, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil {
		return nil, err
	}
	if claims, ok := token.Claims.(*Claims); ok && token.Valid {
		return claims, nil
	}
	return nil, fmt.Errorf("invalid token")
}

func findUserByEmail(email string) (string, string, error) {
	if database.DB != nil {
		var userID, hashedPassword string
		err := database.DB.QueryRow(
			"SELECT user_id, hashed_password FROM users WHERE email = ?",
			strings.ToLower(email),
		).Scan(&userID, &hashedPassword)
		if err != nil {
			return "", "", fmt.Errorf("user not found")
		}
		return userID, hashedPassword, nil
	}
	return "", "", fmt.Errorf("database not initialized")
}

func createUser(email, hashedPassword string) (string, error) {
	if database.DB == nil {
		return "", fmt.Errorf("database not initialized")
	}

	userID := fmt.Sprintf("user_%d", time.Now().UnixNano())
	_, err := database.DB.Exec(
		"INSERT INTO users (user_id, email, hashed_password) VALUES (?, ?, ?)",
		userID, strings.ToLower(email), hashedPassword,
	)
	if err != nil {
		return "", fmt.Errorf("email already exists")
	}
	return userID, nil
}
