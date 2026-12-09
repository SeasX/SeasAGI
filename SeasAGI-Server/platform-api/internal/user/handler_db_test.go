package user

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

func initUserTestDB(t *testing.T) {
	t.Helper()
	database.Close()
	if err := database.Init(filepath.Join(t.TempDir(), "user-test.db")); err != nil {
		t.Fatalf("database init failed: %v", err)
	}
	t.Cleanup(database.Close)
}

func insertUser(t *testing.T, userID, email, optimizationConfig string) {
	t.Helper()
	if _, err := database.DB.Exec(
		`INSERT INTO users (user_id, email, hashed_password, optimization_config) VALUES (?, ?, ?, ?)`,
		userID, email, "hash", optimizationConfig,
	); err != nil {
		t.Fatalf("insert user failed: %v", err)
	}
}

// newUserRouter builds a test router with user_id/email injected.
func newUserRouter(method, path, userID, email string, handler gin.HandlerFunc) *gin.Engine {
	router := gin.New()
	router.Handle(method, path, func(c *gin.Context) {
		c.Set("user_id", userID)
		c.Set("email", email)
		handler(c)
	})
	return router
}

func serveUser(router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, req)
	return recorder
}

// An existing user should get the timestamp from the database along with the email from the context.
func TestGetProfileExistingUser(t *testing.T) {
	initUserTestDB(t)
	if _, err := database.DB.Exec(
		`INSERT INTO users (user_id, email, hashed_password, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		"user-profile", "db@example.com", "hash", "2024-01-02 03:04:05", "2024-06-07 08:09:10",
	); err != nil {
		t.Fatalf("insert user failed: %v", err)
	}

	router := newUserRouter(http.MethodGet, "/user/profile", "user-profile", "ctx@example.com", GetProfile)
	recorder := serveUser(router, http.MethodGet, "/user/profile", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}

	var profile UserProfile
	if err := json.Unmarshal(recorder.Body.Bytes(), &profile); err != nil {
		t.Fatalf("decode profile failed: %v", err)
	}
	if profile.UserID != "user-profile" || profile.Email != "ctx@example.com" {
		t.Errorf("profile identity = %+v", profile)
	}
	if profile.CreatedAt == "" || profile.UpdatedAt == "" {
		t.Errorf("profile timestamps should be populated: %+v", profile)
	}
}

// When no user is found it still returns 200, only echoing user_id and email.
func TestGetProfileMissingUser(t *testing.T) {
	initUserTestDB(t)

	router := newUserRouter(http.MethodGet, "/user/profile", "ghost", "ghost@example.com", GetProfile)
	recorder := serveUser(router, http.MethodGet, "/user/profile", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var profile UserProfile
	if err := json.Unmarshal(recorder.Body.Bytes(), &profile); err != nil {
		t.Fatalf("decode profile failed: %v", err)
	}
	if profile.UserID != "ghost" || profile.Email != "ghost@example.com" {
		t.Errorf("profile = %+v", profile)
	}
	if profile.CreatedAt != "" || profile.UpdatedAt != "" {
		t.Errorf("unexpected timestamps for missing user: %+v", profile)
	}
}

// Optimization config: unset or invalid JSON both return null; a valid config is returned as-is.
func TestGetOptimizationConfig(t *testing.T) {
	initUserTestDB(t)
	insertUser(t, "user-empty", "empty@example.com", "")
	insertUser(t, "user-bad", "bad@example.com", "not-json")
	insertUser(t, "user-ok", "ok@example.com", `{"mode":"quality","penalty_enabled":true,"penalty_decay_sec":30}`)

	cases := []struct {
		name     string
		userID   string
		wantNull bool
	}{
		{"missing-user", "user-missing", true},
		{"empty-config", "user-empty", true},
		{"invalid-json", "user-bad", true},
		{"valid-config", "user-ok", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router := newUserRouter(http.MethodGet, "/user/optimization", tc.userID, "", GetOptimizationConfig)
			recorder := serveUser(router, http.MethodGet, "/user/optimization", "")
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
			}
			var payload struct {
				Config *OptimizationConfig `json:"config"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode config failed: %v", err)
			}
			if tc.wantNull {
				if payload.Config != nil {
					t.Fatalf("config = %+v, want null", payload.Config)
				}
				return
			}
			if payload.Config == nil || payload.Config.Mode != "quality" || !payload.Config.PenaltyEnabled || payload.Config.PenaltyDecaySec != 30 {
				t.Fatalf("config = %+v", payload.Config)
			}
		})
	}
}

// Saving the optimization config should write to the database.
func TestSetOptimizationConfigPersists(t *testing.T) {
	initUserTestDB(t)
	insertUser(t, "user-set", "set@example.com", "")

	router := newUserRouter(http.MethodPut, "/user/optimization", "user-set", "", SetOptimizationConfig)
	body := `{"config":{"mode":"balanced","sticky_enabled":true,"sticky_ttl_sec":60}}`
	recorder := serveUser(router, http.MethodPut, "/user/optimization", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}

	var raw string
	if err := database.DB.QueryRow(`SELECT optimization_config FROM users WHERE user_id = ?`, "user-set").Scan(&raw); err != nil {
		t.Fatalf("query optimization_config failed: %v", err)
	}
	var cfg OptimizationConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("decode stored config failed: %v", err)
	}
	if cfg.Mode != "balanced" || !cfg.StickyEnabled || cfg.StickyTTLSec != 60 {
		t.Errorf("stored config = %+v", cfg)
	}
}

func TestSetOptimizationConfigInvalidBody(t *testing.T) {
	initUserTestDB(t)

	router := newUserRouter(http.MethodPut, "/user/optimization", "user-set", "", SetOptimizationConfig)
	recorder := serveUser(router, http.MethodPut, "/user/optimization", `{"config":`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", recorder.Code, recorder.Body.String())
	}
}

// A failing database write returns 500.
func TestSetOptimizationConfigDatabaseError(t *testing.T) {
	initUserTestDB(t)
	if _, err := database.DB.Exec(`DROP TABLE users`); err != nil {
		t.Fatalf("drop users failed: %v", err)
	}

	router := newUserRouter(http.MethodPut, "/user/optimization", "user-set", "", SetOptimizationConfig)
	recorder := serveUser(router, http.MethodPut, "/user/optimization", `{"config":{"mode":"balanced"}}`)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", recorder.Code, recorder.Body.String())
	}
}
