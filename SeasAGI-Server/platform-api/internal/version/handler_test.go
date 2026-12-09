package version

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

// initVersionDB prepares an isolated temporary SQLite database for cases that need one.
func initVersionDB(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if err := database.Init(filepath.Join(t.TempDir(), "version-handler.db")); err != nil {
		t.Fatalf("database init failed: %v", err)
	}
	t.Cleanup(database.Close)
}

// callVersion invokes the handler directly, avoiding real routes.
func callVersion(handler gin.HandlerFunc) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/version", nil)
	handler(c)
	return w
}

// The version check endpoint must return the current version, the minimum version, and the force-upgrade flag.
func TestCheck(t *testing.T) {
	w := callVersion(Check)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if payload["version"] != "0.2.7" {
		t.Fatalf("version = %v, want 0.2.7", payload["version"])
	}
	if payload["minimum_version"] != "0.1.0" {
		t.Fatalf("minimum_version = %v, want 0.1.0", payload["minimum_version"])
	}
	if payload["force_upgrade"] != false {
		t.Fatalf("force_upgrade = %v, want false", payload["force_upgrade"])
	}
}

// The migration list returns applied migration records when the database is healthy.
func TestMigrationsSuccess(t *testing.T) {
	initVersionDB(t)

	w := callVersion(Migrations)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	var payload struct {
		Object string              `json:"object"`
		Data   []map[string]string `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if payload.Object != "list" {
		t.Fatalf("object = %q, want list", payload.Object)
	}
	if len(payload.Data) == 0 {
		t.Fatal("expected at least one applied migration")
	}
	if payload.Data[0]["version"] == "" {
		t.Fatalf("migration entry missing version: %+v", payload.Data[0])
	}
}

// A failing migration table query must return 500 with an error message.
func TestMigrationsDatabaseError(t *testing.T) {
	initVersionDB(t)
	if _, err := database.DB.Exec(`DROP TABLE schema_migrations`); err != nil {
		t.Fatalf("drop schema_migrations failed: %v", err)
	}

	w := callVersion(Migrations)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
	}
	var payload map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if payload["error"] == "" {
		t.Fatalf("expected error body, got %q", w.Body.String())
	}
}
