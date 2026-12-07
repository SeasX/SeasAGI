package admin

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/timeutil"
	"github.com/gin-gonic/gin"
)

// initAdminHandlerDB initializes a temporary SQLite database with the full schema.
func initAdminHandlerDB(t *testing.T) *sql.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if err := database.Init(filepath.Join(t.TempDir(), "admin-handler.db")); err != nil {
		t.Fatalf("database init failed: %v", err)
	}
	t.Cleanup(database.Close)
	return database.DB
}

// openBareDB opens a temporary SQLite database, optionally running DDL, without going through database.Init.
func openBareDB(t *testing.T, schema string) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bare.db")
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

// useBareDB swaps the global database for a bare one (both reads and writes point at it) and restores it when the test ends.
func useBareDB(t *testing.T, schema string) {
	t.Helper()
	db := openBareDB(t, schema)
	prevDB, prevRead := database.DB, database.ReadDB
	database.DB = db
	database.ReadDB = nil
	t.Cleanup(func() {
		database.DB = prevDB
		database.ReadDB = prevRead
		db.Close()
	})
}

// callAdminHandler invokes the handler directly, which suits cases without route parameters.
func callAdminHandler(t *testing.T, h gin.HandlerFunc, method, target, body string) *httptest.ResponseRecorder {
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

func serveAdmin(r *gin.Engine, method, target, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	r.ServeHTTP(w, req)
	return w
}

func decodeJSONMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("unmarshal response failed: %v: %s", err, body)
	}
	return m
}

func TestListUsersReturnsRows(t *testing.T) {
	db := initAdminHandlerDB(t)
	if _, err := db.Exec(`INSERT INTO users (user_id, email, hashed_password, created_at, updated_at) VALUES
		('u1', 'a@example.com', 'h', '2026-01-01 00:00:00', '2026-01-01 00:00:00'),
		('u2', 'b@example.com', 'h', '2026-02-01 00:00:00', '2026-02-01 00:00:00')`); err != nil {
		t.Fatalf("seed users failed: %v", err)
	}

	r := gin.New()
	r.GET("/users", ListUsers)
	w := serveAdmin(r, http.MethodGet, "/users", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	m := decodeJSONMap(t, w.Body.Bytes())
	data, ok := m["data"].([]any)
	if !ok || len(data) != 2 {
		t.Fatalf("unexpected data: %s", w.Body.String())
	}
	first, _ := data[0].(map[string]any)
	if first["user_id"] != "u2" {
		t.Fatalf("expected created_at DESC order, got %v", first["user_id"])
	}
}

func TestListUsersEmptyReturnsArray(t *testing.T) {
	initAdminHandlerDB(t)
	r := gin.New()
	r.GET("/users", ListUsers)
	w := serveAdmin(r, http.MethodGet, "/users", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	m := decodeJSONMap(t, w.Body.Bytes())
	data, ok := m["data"].([]any)
	if !ok || len(data) != 0 {
		t.Fatalf("expected empty array, got %s", w.Body.String())
	}
}

func TestListUsersQueryError(t *testing.T) {
	useBareDB(t, "")
	r := gin.New()
	r.GET("/users", ListUsers)
	w := serveAdmin(r, http.MethodGet, "/users", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
}

func TestListUsersScanError(t *testing.T) {
	useBareDB(t, `CREATE TABLE users (user_id TEXT, email TEXT, created_at TEXT, updated_at TEXT);
		INSERT INTO users VALUES ('u', 'e@example.com', NULL, 'x');`)
	r := gin.New()
	r.GET("/users", ListUsers)
	w := serveAdmin(r, http.MethodGet, "/users", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
	}
}

func TestGetUserFoundAndNotFound(t *testing.T) {
	db := initAdminHandlerDB(t)
	if _, err := db.Exec(`INSERT INTO users (user_id, email, hashed_password) VALUES ('u1', 'a@example.com', 'h')`); err != nil {
		t.Fatalf("seed user failed: %v", err)
	}
	r := gin.New()
	r.GET("/users/:id", GetUser)

	w := serveAdmin(r, http.MethodGet, "/users/u1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	m := decodeJSONMap(t, w.Body.Bytes())
	if m["user_id"] != "u1" || m["email"] != "a@example.com" {
		t.Fatalf("unexpected user: %s", w.Body.String())
	}

	w = serveAdmin(r, http.MethodGet, "/users/missing", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}

func TestDeleteUserSuccessAndNotFound(t *testing.T) {
	db := initAdminHandlerDB(t)
	if _, err := db.Exec(`INSERT INTO users (user_id, email, hashed_password) VALUES ('u1', 'a@example.com', 'h');
		INSERT INTO usage_records (user_id, channel_id, model) VALUES ('u1', 'c1', 'm1');`); err != nil {
		t.Fatalf("seed failed: %v", err)
	}
	r := gin.New()
	r.DELETE("/users/:id", DeleteUser)

	w := serveAdmin(r, http.MethodDelete, "/users/u1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM users WHERE user_id = 'u1'`).Scan(&count); err != nil {
		t.Fatalf("count users failed: %v", err)
	}
	if count != 0 {
		t.Fatal("user was not deleted")
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM usage_records WHERE user_id = 'u1'`).Scan(&count); err != nil {
		t.Fatalf("count usage failed: %v", err)
	}
	if count != 0 {
		t.Fatal("usage records were not deleted")
	}

	w = serveAdmin(r, http.MethodDelete, "/users/missing", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}

func TestDeleteUserDBError(t *testing.T) {
	useBareDB(t, "")
	r := gin.New()
	r.DELETE("/users/:id", DeleteUser)
	w := serveAdmin(r, http.MethodDelete, "/users/u1", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
}

func TestSeedChannelVariants(t *testing.T) {
	db := initAdminHandlerDB(t)
	r := gin.New()
	r.POST("/channels", SeedChannel)

	// enabled omitted + channel_type omitted
	w := serveAdmin(r, http.MethodPost, "/channels",
		`{"channel_id":"c1","provider_type":"openai","display_name":"C1","base_url":"http://x"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var channelType string
	var enabled int
	if err := db.QueryRow(`SELECT channel_type, enabled FROM channels WHERE channel_id = 'c1'`).Scan(&channelType, &enabled); err != nil {
		t.Fatalf("query channel failed: %v", err)
	}
	if channelType != "platform" || enabled != 1 {
		t.Fatalf("unexpected defaults: type=%q enabled=%d", channelType, enabled)
	}

	// enabled=false
	w = serveAdmin(r, http.MethodPost, "/channels",
		`{"channel_id":"c2","channel_type":"custom","provider_type":"openai","display_name":"C2","base_url":"http://y","enabled":false}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d", w.Code)
	}
	if err := db.QueryRow(`SELECT enabled FROM channels WHERE channel_id = 'c2'`).Scan(&enabled); err != nil {
		t.Fatalf("query channel failed: %v", err)
	}
	if enabled != 0 {
		t.Fatalf("expected disabled channel, got enabled=%d", enabled)
	}

	// Invalid JSON
	w = serveAdmin(r, http.MethodPost, "/channels", `{`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestSeedChannelDBError(t *testing.T) {
	useBareDB(t, "")
	r := gin.New()
	r.POST("/channels", SeedChannel)
	w := serveAdmin(r, http.MethodPost, "/channels",
		`{"channel_id":"c1","provider_type":"openai","display_name":"C1","base_url":"http://x"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
}

func TestSeedChannelModelsVariants(t *testing.T) {
	db := initAdminHandlerDB(t)
	if _, err := db.Exec(`INSERT INTO channels (channel_id, provider_type, display_name, base_url)
		VALUES ('c1', 'openai', 'C1', 'http://x')`); err != nil {
		t.Fatalf("seed channel failed: %v", err)
	}
	r := gin.New()
	r.POST("/channels/:id/models", SeedChannelModels)

	w := serveAdmin(r, http.MethodPost, "/channels/c1/models",
		`{"models":[{"model_id":"m1","model_name":"M1"},{"model_id":"m2","model_name":"M2","capability":"embedding"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var capability string
	if err := db.QueryRow(`SELECT capability FROM channel_models WHERE channel_id = 'c1' AND model_id = 'm1'`).Scan(&capability); err != nil {
		t.Fatalf("query model failed: %v", err)
	}
	if capability != "chat" {
		t.Fatalf("expected default capability chat, got %q", capability)
	}

	// Empty model list
	w = serveAdmin(r, http.MethodPost, "/channels/c1/models", `{"models":[]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM channel_models WHERE channel_id = 'c1'`).Scan(&count); err != nil {
		t.Fatalf("count models failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected models cleared, got %d", count)
	}

	// Invalid JSON
	w = serveAdmin(r, http.MethodPost, "/channels/c1/models", `{`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestGetUsageStatsFilters(t *testing.T) {
	db := initAdminHandlerDB(t)
	now := timeutil.FormatSQLite(time.Now())
	if _, err := db.Exec(`INSERT INTO usage_records
		(user_id, channel_id, model, input_tokens, output_tokens, request_count, is_error, recorded_at)
		VALUES ('u1', 'c1', 'm1', 10, 5, 2, 1, ?),
		       ('u2', 'c1', 'm1', 100, 100, 100, 0, '2000-01-01 00:00:00')`, now); err != nil {
		t.Fatalf("seed usage failed: %v", err)
	}

	r := gin.New()
	r.GET("/usage", GetUsageStats)

	// Explicit user + day
	w := serveAdmin(r, http.MethodGet, "/usage?user_id=u1&period=day", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	m := decodeJSONMap(t, w.Body.Bytes())
	if m["total_requests"].(float64) != 2 || m["total_tokens"].(float64) != 15 || m["distinct_users"].(float64) != 1 {
		t.Fatalf("unexpected user stats: %s", w.Body.String())
	}

	// No user + week (older records should be excluded)
	w = serveAdmin(r, http.MethodGet, "/usage?period=week", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	m = decodeJSONMap(t, w.Body.Bytes())
	if m["total_requests"].(float64) != 2 || m["total_errors"].(float64) != 1 {
		t.Fatalf("unexpected global stats: %s", w.Body.String())
	}

	// Default month
	w = serveAdmin(r, http.MethodGet, "/usage", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	m = decodeJSONMap(t, w.Body.Bytes())
	if m["period"] != "month" {
		t.Fatalf("expected default period month, got %v", m["period"])
	}
}

func TestListAllUsage(t *testing.T) {
	db := initAdminHandlerDB(t)
	if _, err := db.Exec(`INSERT INTO usage_records (user_id, channel_id, model, input_tokens, output_tokens)
		VALUES ('u1', 'c1', 'm1', 1, 2), ('u2', 'c2', 'm2', 3, 4)`); err != nil {
		t.Fatalf("seed usage failed: %v", err)
	}
	r := gin.New()
	r.GET("/usage/all", ListAllUsage)

	w := serveAdmin(r, http.MethodGet, "/usage/all", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	m := decodeJSONMap(t, w.Body.Bytes())
	data, ok := m["data"].([]any)
	if !ok || len(data) != 2 {
		t.Fatalf("unexpected data: %s", w.Body.String())
	}

	// Empty database returns an empty array
	if _, err := db.Exec(`DELETE FROM usage_records`); err != nil {
		t.Fatalf("clear usage failed: %v", err)
	}
	w = serveAdmin(r, http.MethodGet, "/usage/all", "")
	m = decodeJSONMap(t, w.Body.Bytes())
	data, ok = m["data"].([]any)
	if !ok || len(data) != 0 {
		t.Fatalf("expected empty array, got %s", w.Body.String())
	}
}

func TestListAllUsageQueryError(t *testing.T) {
	useBareDB(t, "")
	r := gin.New()
	r.GET("/usage/all", ListAllUsage)
	w := serveAdmin(r, http.MethodGet, "/usage/all", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
}

func TestListAllUsageScanError(t *testing.T) {
	useBareDB(t, `CREATE TABLE usage_records (
		user_id TEXT, device_id TEXT, channel_id TEXT, model TEXT, capability TEXT,
		input_tokens INTEGER, output_tokens INTEGER, request_count INTEGER, latency_ms INTEGER,
		status_code INTEGER, is_error INTEGER, recorded_at TEXT);
		INSERT INTO usage_records (user_id, channel_id, model, input_tokens, recorded_at)
		VALUES ('u1', 'c1', 'm1', NULL, '2026-01-01 00:00:00');`)
	r := gin.New()
	r.GET("/usage/all", ListAllUsage)
	w := serveAdmin(r, http.MethodGet, "/usage/all", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
	}
}

func TestListUserCustomChannels(t *testing.T) {
	db := initAdminHandlerDB(t)
	if _, err := db.Exec(`INSERT INTO user_custom_channels
		(channel_id, user_id, provider_type, display_name, base_url, models, enabled)
		VALUES ('cc1', 'u1', 'openai', 'CC1', 'http://x', '["m1"]', 1),
		       ('cc2', 'u1', 'openai', 'CC2', 'http://y', '[]', 0)`); err != nil {
		t.Fatalf("seed custom channels failed: %v", err)
	}
	r := gin.New()
	r.GET("/users/:id/channels", ListUserCustomChannels)

	w := serveAdmin(r, http.MethodGet, "/users/u1/channels", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	m := decodeJSONMap(t, w.Body.Bytes())
	data, ok := m["data"].([]any)
	if !ok || len(data) != 2 {
		t.Fatalf("unexpected data: %s", w.Body.String())
	}
	if m["object"] != "list" {
		t.Fatalf("unexpected object: %v", m["object"])
	}
}

func TestListUserCustomChannelsMissingUserID(t *testing.T) {
	// Call the handler directly, bypassing the router (Param("id") is empty)
	w := callAdminHandler(t, ListUserCustomChannels, http.MethodGet, "/users//channels", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestListUserCustomChannelsQueryError(t *testing.T) {
	useBareDB(t, "")
	r := gin.New()
	r.GET("/users/:id/channels", ListUserCustomChannels)
	w := serveAdmin(r, http.MethodGet, "/users/u1/channels", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
}

func TestPeriodStartUTC(t *testing.T) {
	monday := time.Date(2026, 11, 30, 15, 30, 0, 0, time.UTC) // Monday
	sunday := time.Date(2026, 11, 29, 15, 30, 0, 0, time.UTC) // Sunday

	cases := []struct {
		name   string
		now    time.Time
		period string
		want   time.Time
	}{
		{"day", monday, "day", time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)},
		{"week-monday", monday, "week", time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)},
		{"week-sunday", sunday, "week", time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)},
		{"default-month", monday, "year", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := periodStartUTC(tc.now, tc.period); !got.Equal(tc.want) {
				t.Fatalf("periodStartUTC = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSqliteTimestamp(t *testing.T) {
	ts := time.Date(2026, 11, 30, 8, 9, 10, 0, time.UTC)
	if got := sqliteTimestamp(ts); got != "2026-11-30 08:09:10" {
		t.Fatalf("sqliteTimestamp = %q", got)
	}
}
