package auth

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

// initAuthHandlerDB initializes a temporary SQLite database with the full schema.
func initAuthHandlerDB(t *testing.T) *sql.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if err := database.Init(filepath.Join(t.TempDir(), "auth-handler.db")); err != nil {
		t.Fatalf("database init failed: %v", err)
	}
	t.Cleanup(database.Close)
	return database.DB
}

// openAuthBareDB opens a bare database without going through database.Init.
func openAuthBareDB(t *testing.T, schema string) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "auth-bare.db")
	for _, driver := range []string{"sqlite3", "sqlite"} {
		db, err := sql.Open(driver, path)
		if err != nil {
			continue
		}
		if err := db.Ping(); err != nil {
			db.Close()
			continue
		}
		if schema != "" {
			if _, err := db.Exec(schema); err != nil {
				db.Close()
				continue
			}
		}
		return db
	}
	t.Skip("no sqlite driver available for tests")
	return nil
}

// useAuthBareDB swaps the global database for a bare one and restores it when the test ends.
func useAuthBareDB(t *testing.T, schema string) {
	t.Helper()
	db := openAuthBareDB(t, schema)
	prev := database.DB
	database.DB = db
	t.Cleanup(func() {
		database.DB = prev
		db.Close()
	})
}

func resetLoginLimiter() {
	loginLimiter.mu.Lock()
	loginLimiter.entries = map[string]*attemptEntry{}
	loginLimiter.mu.Unlock()
}

func resetRegisterLimiter() {
	registerLimiter.mu.Lock()
	registerLimiter.entries = map[string]*attemptEntry{}
	registerLimiter.mu.Unlock()
}

// callAuthHandler invokes the handler directly, which suits cases without route parameters.
func callAuthHandler(t *testing.T, h gin.HandlerFunc, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		c.Request.Header.Set("Content-Type", "application/json")
	}
	h(c)
	return w
}

func decodeAuthJSON(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("unmarshal response failed: %v: %s", err, body)
	}
	return m
}

func seedPasswordUser(t *testing.T, db *sql.DB, userID, email, password string) {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("bcrypt failed: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO users (user_id, email, hashed_password) VALUES (?, ?, ?)`,
		userID, email, string(hash)); err != nil {
		t.Fatalf("seed user failed: %v", err)
	}
}

func TestAttemptLimiterAllowAndCleanup(t *testing.T) {
	l := newAttemptLimiter(2, time.Minute)
	if !l.Allow("a") {
		t.Fatal("first attempt should pass")
	}
	if !l.Allow("a") {
		t.Fatal("second attempt should pass")
	}
	if l.Allow("a") {
		t.Fatal("third attempt should be limited")
	}

	// Reset after the expiry window
	l.entries["b"] = &attemptEntry{count: 2, resetAt: time.Now().Add(-time.Minute)}
	if !l.Allow("b") {
		t.Fatal("expired window should reset")
	}

	// Purge expired entries once above 1024
	l2 := newAttemptLimiter(100, time.Minute)
	for i := 0; i < 1024; i++ {
		l2.entries[string(rune(i))] = &attemptEntry{count: 1, resetAt: time.Now().Add(-time.Minute)}
	}
	if !l2.Allow("brand-new") {
		t.Fatal("new key should pass")
	}
	if len(l2.entries) > 2 {
		t.Fatalf("expected cleanup, got %d entries", len(l2.entries))
	}
}

func TestValidatePasswordStrength(t *testing.T) {
	cases := []struct {
		name     string
		password string
		wantErr  bool
	}{
		{"too-short", "a1", true},
		{"too-long", strings.Repeat("a", 128) + "1", true},
		{"letters-only", "abcdefgh", true},
		{"digits-only", "12345678", true},
		{"valid", "abcd1234", false},
		{"unicode-valid", "密码密码密码1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validatePasswordStrength(tc.password); (err != nil) != tc.wantErr {
				t.Fatalf("validatePasswordStrength(%q) err=%v wantErr=%v", tc.password, err, tc.wantErr)
			}
		})
	}
}

func TestLoginInvalidJSON(t *testing.T) {
	resetLoginLimiter()
	t.Cleanup(resetLoginLimiter)
	w := callAuthHandler(t, Login, http.MethodPost, "/api/v1/auth/login", `{`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestLoginUserNotFound(t *testing.T) {
	initAuthHandlerDB(t)
	resetLoginLimiter()
	t.Cleanup(resetLoginLimiter)
	t.Setenv("JWT_SECRET", "login-secret")
	t.Setenv("JWT_REFRESH_SECRET", "login-refresh-secret")

	w := callAuthHandler(t, Login, http.MethodPost, "/api/v1/auth/login",
		`{"email":"nobody@example.com","password":"Secret123"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401: %s", w.Code, w.Body.String())
	}
}

func TestLoginWrongPassword(t *testing.T) {
	db := initAuthHandlerDB(t)
	seedPasswordUser(t, db, "u-login", "login@example.com", "Secret123")
	resetLoginLimiter()
	t.Cleanup(resetLoginLimiter)
	t.Setenv("JWT_SECRET", "login-secret")
	t.Setenv("JWT_REFRESH_SECRET", "login-refresh-secret")

	w := callAuthHandler(t, Login, http.MethodPost, "/api/v1/auth/login",
		`{"email":"login@example.com","password":"WrongPass1"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

func TestLoginSuccess(t *testing.T) {
	db := initAuthHandlerDB(t)
	seedPasswordUser(t, db, "u-login", "login@example.com", "Secret123")
	resetLoginLimiter()
	t.Cleanup(resetLoginLimiter)
	t.Setenv("JWT_SECRET", "login-secret")
	t.Setenv("JWT_REFRESH_SECRET", "login-refresh-secret")

	w := callAuthHandler(t, Login, http.MethodPost, "/api/v1/auth/login",
		`{"email":"login@example.com","password":"Secret123"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	m := decodeAuthJSON(t, w.Body.Bytes())
	if m["access_token"] == "" || m["refresh_token"] == "" || m["expires_in"].(float64) != 86400 {
		t.Fatalf("unexpected token response: %s", w.Body.String())
	}
}

func TestLoginRateLimited(t *testing.T) {
	resetLoginLimiter()
	t.Cleanup(resetLoginLimiter)
	t.Setenv("JWT_SECRET", "login-secret")
	t.Setenv("JWT_REFRESH_SECRET", "login-refresh-secret")

	for i := 0; i < 10; i++ {
		w := callAuthHandler(t, Login, http.MethodPost, "/api/v1/auth/login",
			`{"email":"nobody@example.com","password":"Secret123"}`)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want 401", i+1, w.Code)
		}
	}
	w := callAuthHandler(t, Login, http.MethodPost, "/api/v1/auth/login",
		`{"email":"nobody@example.com","password":"Secret123"}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
}

func TestRegisterInvalidJSON(t *testing.T) {
	resetRegisterLimiter()
	t.Cleanup(resetRegisterLimiter)
	w := callAuthHandler(t, Register, http.MethodPost, "/api/v1/auth/register", `{`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestRegisterWeakPassword(t *testing.T) {
	resetRegisterLimiter()
	t.Cleanup(resetRegisterLimiter)
	w := callAuthHandler(t, Register, http.MethodPost, "/api/v1/auth/register",
		`{"email":"weak@example.com","password":"short"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestRegisterRateLimited(t *testing.T) {
	resetRegisterLimiter()
	t.Cleanup(resetRegisterLimiter)
	for i := 0; i < 5; i++ {
		w := callAuthHandler(t, Register, http.MethodPost, "/api/v1/auth/register",
			`{"email":"rate@example.com","password":"short"}`)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("attempt %d status = %d, want 400", i+1, w.Code)
		}
	}
	w := callAuthHandler(t, Register, http.MethodPost, "/api/v1/auth/register",
		`{"email":"rate@example.com","password":"short"}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
}

func TestRegisterSuccessAndDuplicate(t *testing.T) {
	db := initAuthHandlerDB(t)
	resetRegisterLimiter()
	t.Cleanup(resetRegisterLimiter)
	t.Setenv("JWT_SECRET", "register-secret")
	t.Setenv("JWT_REFRESH_SECRET", "register-refresh-secret")

	w := callAuthHandler(t, Register, http.MethodPost, "/api/v1/auth/register",
		`{"email":"New@Example.com","password":"Secret123"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	m := decodeAuthJSON(t, w.Body.Bytes())
	if m["access_token"] == "" || m["refresh_token"] == "" {
		t.Fatalf("unexpected token response: %s", w.Body.String())
	}
	var email string
	if err := db.QueryRow(`SELECT email FROM users WHERE email = 'new@example.com'`).Scan(&email); err != nil {
		t.Fatalf("registered user not found: %v", err)
	}

	// Duplicate registration
	w = callAuthHandler(t, Register, http.MethodPost, "/api/v1/auth/register",
		`{"email":"new@example.com","password":"Secret123"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
}

func TestRefreshTokenInvalidJSON(t *testing.T) {
	w := callAuthHandler(t, RefreshToken, http.MethodPost, "/api/v1/auth/refresh", `{`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestRefreshTokenInvalid(t *testing.T) {
	t.Setenv("JWT_REFRESH_SECRET", "refresh-secret")
	w := callAuthHandler(t, RefreshToken, http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"not-a-token"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

func TestRefreshTokenSuccess(t *testing.T) {
	db := initAuthHandlerDB(t)
	if _, err := db.Exec(`INSERT INTO users (user_id, email, hashed_password) VALUES ('u-refresh', 'refresh@example.com', 'h')`); err != nil {
		t.Fatalf("seed user failed: %v", err)
	}
	t.Setenv("JWT_SECRET", "refresh-access-secret")
	t.Setenv("JWT_REFRESH_SECRET", "refresh-secret")

	refresh, err := generateRefreshToken("u-refresh")
	if err != nil {
		t.Fatalf("generateRefreshToken: %v", err)
	}
	w := callAuthHandler(t, RefreshToken, http.MethodPost, "/api/v1/auth/refresh",
		`{"refresh_token":"`+refresh+`"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	m := decodeAuthJSON(t, w.Body.Bytes())
	if m["access_token"] == "" || m["expires_in"].(float64) != 86400 {
		t.Fatalf("unexpected response: %s", w.Body.String())
	}
}

func callLogout(t *testing.T, userID string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	if userID != "" {
		c.Set("user_id", userID)
	}
	Logout(c)
	return w
}

func TestLogoutWithoutUserOrDB(t *testing.T) {
	// No user_id
	if w := callLogout(t, ""); w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	// Database unavailable
	prev := database.DB
	database.DB = nil
	if w := callLogout(t, "u-x"); w.Code != http.StatusOK {
		database.DB = prev
		t.Fatalf("status = %d, want 200", w.Code)
	}
	database.DB = prev
}

func TestLogoutDBError(t *testing.T) {
	useAuthBareDB(t, "")
	if w := callLogout(t, "u-x"); w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
}

func TestMiddlewareRejectsMissingAndInvalidToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", "middleware-secret")
	prev := database.DB
	database.DB = nil
	t.Cleanup(func() { database.DB = prev })

	r := gin.New()
	r.GET("/probe", Middleware(), func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/probe", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("missing header status = %d, want 401", w.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/probe", nil)
	req.Header.Set("Authorization", "Bearer bad-token")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("invalid token status = %d, want 401", w.Code)
	}

	tokenStr, err := generateAccessToken("u-mw", "mw@example.com")
	if err != nil {
		t.Fatalf("generateAccessToken: %v", err)
	}
	req = httptest.NewRequest(http.MethodGet, "/probe", nil)
	req.Header.Set("Authorization", "Bearer "+tokenStr)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("valid token status = %d: %s", w.Code, w.Body.String())
	}
}

func TestLookupTenantIDEmptyCases(t *testing.T) {
	prev := database.DB
	database.DB = nil
	if got := lookupTenantID("u1"); got != "" {
		database.DB = prev
		t.Fatalf("expected empty tenant without DB, got %q", got)
	}
	database.DB = prev

	initAuthHandlerDB(t)
	if got := lookupTenantID(""); got != "" {
		t.Fatalf("expected empty tenant for empty user, got %q", got)
	}
	if got := lookupTenantID("missing"); got != "" {
		t.Fatalf("expected empty tenant for missing user, got %q", got)
	}
}

func TestValidateTokenWithSecretEmptySecret(t *testing.T) {
	if _, err := validateTokenWithSecret("any", ""); err == nil {
		t.Fatal("expected error when secret is empty")
	}
}

func TestFindUserByEmail(t *testing.T) {
	prev := database.DB
	database.DB = nil
	if _, _, err := findUserByEmail("x@example.com"); err == nil {
		database.DB = prev
		t.Fatal("expected error without database")
	}
	database.DB = prev

	db := initAuthHandlerDB(t)
	if _, err := db.Exec(`INSERT INTO users (user_id, email, hashed_password) VALUES ('u-find', 'find@example.com', 'hash')`); err != nil {
		t.Fatalf("seed user failed: %v", err)
	}
	userID, hash, err := findUserByEmail("find@example.com")
	if err != nil {
		t.Fatalf("findUserByEmail: %v", err)
	}
	if userID != "u-find" || hash != "hash" {
		t.Fatalf("unexpected result: %q %q", userID, hash)
	}
	if _, _, err := findUserByEmail("nobody@example.com"); err == nil {
		t.Fatal("expected error for missing user")
	}
}

func TestCreateUser(t *testing.T) {
	prev := database.DB
	database.DB = nil
	if _, err := createUser("x@example.com", "h"); err == nil {
		database.DB = prev
		t.Fatal("expected error without database")
	}
	database.DB = prev

	db := initAuthHandlerDB(t)
	userID, err := createUser("Create@Example.com", "h")
	if err != nil {
		t.Fatalf("createUser: %v", err)
	}
	var email string
	if err := db.QueryRow(`SELECT email FROM users WHERE user_id = ?`, userID).Scan(&email); err != nil {
		t.Fatalf("created user not found: %v", err)
	}
	if email != "create@example.com" {
		t.Fatalf("expected lowercased email, got %q", email)
	}
	if _, err := createUser("create@example.com", "h"); err == nil {
		t.Fatal("expected duplicate email error")
	}
}
