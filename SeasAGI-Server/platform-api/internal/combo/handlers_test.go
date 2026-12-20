package combo

import (
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

// initComboDB prepares an isolated temporary SQLite database for each case to avoid cross-case pollution.
func initComboDB(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if err := database.Init(filepath.Join(t.TempDir(), "combo-handler.db")); err != nil {
		t.Fatalf("database init failed: %v", err)
	}
	t.Cleanup(database.Close)
}

type comboCall struct {
	method string
	target string
	body   string
	params gin.Params
	values map[string]string
}

// callCombo builds a gin.TestContext and invokes the handler directly, injecting params and context values as needed.
func callCombo(handler gin.HandlerFunc, call comboCall) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	var body io.Reader
	if call.body != "" {
		body = strings.NewReader(call.body)
	}
	c.Request = httptest.NewRequest(call.method, call.target, body)
	if body != nil {
		c.Request.Header.Set("Content-Type", "application/json")
	}
	c.Params = call.params
	for k, v := range call.values {
		c.Set(k, v)
	}
	handler(c)
	return w
}

func comboParam(key, value string) gin.Params {
	return gin.Params{{Key: key, Value: value}}
}

func mustExecCombo(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := database.DB.Exec(query, args...); err != nil {
		t.Fatalf("exec failed: %v (query=%s)", err, query)
	}
}

// insertCombo writes a minimal usable model_combos record, leaving the other fields at their defaults.
func insertCombo(t *testing.T, comboID, scope, ownerID, tenantID, logicalName, status, stepsJSON string) {
	t.Helper()
	mustExecCombo(t,
		`INSERT INTO model_combos (combo_id, scope, owner_id, tenant_id, logical_name, display_name, description,
			tags, strategy, sticky_uses, steps_json, status, source, version, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, '', '[]', 'fallback', 1, ?, ?, 'local', 1, ?, '2026-06-01 10:00:00', '2026-06-01 10:00:00')`,
		comboID, scope, ownerID, tenantID, logicalName, logicalName, stepsJSON, status, ownerID,
	)
}

func queryComboString(t *testing.T, comboID, column string) string {
	t.Helper()
	var value string
	if err := database.DB.QueryRow(`SELECT `+column+` FROM model_combos WHERE combo_id = ?`, comboID).Scan(&value); err != nil {
		t.Fatalf("query %s failed: %v", column, err)
	}
	return value
}

func queryComboInt(t *testing.T, comboID, column string) int {
	t.Helper()
	var value int
	if err := database.DB.QueryRow(`SELECT `+column+` FROM model_combos WHERE combo_id = ?`, comboID).Scan(&value); err != nil {
		t.Fatalf("query %s failed: %v", column, err)
	}
	return value
}

// generateID must emit 32 hex characters with no duplicates.
func TestGenerateIDUniqueHex(t *testing.T) {
	id1 := generateID()
	id2 := generateID()
	if len(id1) != 32 {
		t.Fatalf("id length = %d, want 32", len(id1))
	}
	if _, err := hex.DecodeString(id1); err != nil {
		t.Fatalf("id is not hex: %v", err)
	}
	if id1 == id2 {
		t.Fatalf("two generated ids should differ: %s", id1)
	}
}

type fixedComboScanner struct {
	err error
}

func (s fixedComboScanner) Scan(dest ...interface{}) error {
	if s.err != nil {
		return s.err
	}
	values := map[int]interface{}{
		0: "c1", 1: "user", 2: "u1", 3: "t1",
		4: "logical", 5: "Display", 6: "desc",
		7: `["tag"]`, 8: "fallback", 9: 2, 10: "quick", 11: `{"profile":"fast"}`,
		12: `[{"model":"m"}]`, 13: "active", 14: "local", 15: 7,
		16: "u1", 17: "2026-06-01T10:00:00Z", 18: "not-a-timestamp",
	}
	for i, v := range values {
		switch p := dest[i].(type) {
		case *string:
			*p = v.(string)
		case *int:
			*p = v.(int)
		}
	}
	return nil
}

// scanCombo should normalize legacy RFC3339 timestamps to the SQLite format and keep unparsable values as-is.
func TestScanComboNormalizesLegacyTimestamp(t *testing.T) {
	mc, err := scanCombo(fixedComboScanner{})
	if err != nil {
		t.Fatalf("scanCombo failed: %v", err)
	}
	if mc.ComboID != "c1" || mc.StickyUses != 2 || mc.Version != 7 {
		t.Fatalf("unexpected scan result: %+v", mc)
	}
	if mc.CreatedAt != "2026-06-01 10:00:00" {
		t.Fatalf("created_at = %q, want normalized SQLite format", mc.CreatedAt)
	}
	if mc.UpdatedAt != "not-a-timestamp" {
		t.Fatalf("updated_at = %q, want original value", mc.UpdatedAt)
	}
}

// scanCombo must propagate the underlying Scan error.
func TestScanComboPropagatesError(t *testing.T) {
	if _, err := scanCombo(fixedComboScanner{err: io.ErrUnexpectedEOF}); err == nil {
		t.Fatal("expected scan error to be propagated")
	}
}

// parseSteps should silently ignore invalid JSON instead of panicking.
func TestParseStepsIgnoresInvalidJSON(t *testing.T) {
	mc := ModelCombo{StepsJSON: "not-json", TaskProfileJSON: "also-bad"}
	parseSteps(&mc)
	if mc.Steps != nil || mc.TaskProfile != nil {
		t.Fatalf("invalid JSON should yield nil values: %+v", mc)
	}
}

func TestListUserCombos(t *testing.T) {
	initComboDB(t)

	if w := callCombo(ListUserCombos, comboCall{method: http.MethodGet, target: "/combos"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("no user status = %d, want 401", w.Code)
	}

	insertCombo(t, "c-user", "user", "u1", "", "mine", "active", `[{"model":"m1"}]`)
	insertCombo(t, "c-user-bad", "user", "u1", "", "mine-bad", "active", "not-json")
	insertCombo(t, "c-tenant", "tenant", "u1", "t1", "tenant-combo", "active", `[]`)
	insertCombo(t, "c-other", "user", "u2", "", "other", "active", `[]`)

	w := callCombo(ListUserCombos, comboCall{
		method: http.MethodGet, target: "/combos", values: map[string]string{"user_id": "u1"},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data []ModelCombo `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if len(resp.Data) != 2 {
		t.Fatalf("expected 2 user-scope combos, got %d", len(resp.Data))
	}
	for _, mc := range resp.Data {
		if mc.Scope != "user" || mc.OwnerID != "u1" {
			t.Fatalf("unexpected combo in list: %+v", mc)
		}
	}

	// Returns 500 when the database is unavailable.
	_ = database.DB.Close()
	if w := callCombo(ListUserCombos, comboCall{
		method: http.MethodGet, target: "/combos", values: map[string]string{"user_id": "u1"},
	}); w.Code != http.StatusInternalServerError {
		t.Fatalf("closed db status = %d, want 500", w.Code)
	}
}

func TestGetUserCombo(t *testing.T) {
	initComboDB(t)
	insertCombo(t, "c1", "user", "u1", "", "mine", "active", `[{"model":"m1"}]`)
	mustExecCombo(t, `UPDATE model_combos SET quick_strategy = 'fastest', task_profile = '{"profile":"fast"}' WHERE combo_id = 'c1'`)

	w := callCombo(GetUserCombo, comboCall{
		method: http.MethodGet, target: "/combos/c1",
		params: comboParam("id", "c1"), values: map[string]string{"user_id": "u1"},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("get status = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data ModelCombo `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if resp.Data.QuickStrategy != "fastest" || len(resp.Data.Steps) != 1 || resp.Data.TaskProfile["profile"] != "fast" {
		t.Fatalf("unexpected combo: %+v", resp.Data)
	}

	// Returns 404 when the record is missing or belongs to another user.
	for _, call := range []comboCall{
		{method: http.MethodGet, target: "/combos/missing", params: comboParam("id", "missing"), values: map[string]string{"user_id": "u1"}},
		{method: http.MethodGet, target: "/combos/c1", params: comboParam("id", "c1"), values: map[string]string{"user_id": "u2"}},
	} {
		if w := callCombo(GetUserCombo, call); w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
	}
}

func TestCreateUserComboValidation(t *testing.T) {
	initComboDB(t)

	cases := []struct {
		name     string
		call     comboCall
		wantCode int
	}{
		{
			name:     "缺少 user_id",
			call:     comboCall{method: http.MethodPost, target: "/combos", body: `{"logical_name":"a","steps":[{"model":"m"}]}`},
			wantCode: http.StatusUnauthorized,
		},
		{
			name: "非法 JSON",
			call: comboCall{method: http.MethodPost, target: "/combos", body: `{`,
				values: map[string]string{"user_id": "u1"}},
			wantCode: http.StatusBadRequest,
		},
		{
			name: "缺少 logical_name",
			call: comboCall{method: http.MethodPost, target: "/combos", body: `{"steps":[{"model":"m"}]}`,
				values: map[string]string{"user_id": "u1"}},
			wantCode: http.StatusBadRequest,
		},
		{
			name: "缺少 steps",
			call: comboCall{method: http.MethodPost, target: "/combos", body: `{"logical_name":"a"}`,
				values: map[string]string{"user_id": "u1"}},
			wantCode: http.StatusBadRequest,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if w := callCombo(CreateUserCombo, tc.call); w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.wantCode, w.Body.String())
			}
		})
	}
}

func TestCreateUserComboDefaults(t *testing.T) {
	initComboDB(t)

	w := callCombo(CreateUserCombo, comboCall{
		method: http.MethodPost, target: "/combos",
		body:   `{"logical_name":"fast","display_name":"Fast","steps":[{"model":"gpt-4o-mini"}]}`,
		values: map[string]string{"user_id": "u1"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data ModelCombo `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	got := resp.Data
	if got.Scope != "user" || got.OwnerID != "u1" || got.Strategy != "fallback" ||
		got.Status != "draft" || got.Source != "local" || got.Version != 1 || got.Tags != "[]" {
		t.Fatalf("unexpected defaults: %+v", got)
	}
	if len(got.Steps) != 1 || got.Steps[0].Model != "gpt-4o-mini" {
		t.Fatalf("steps not echoed: %+v", got.Steps)
	}
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$`).MatchString(got.CreatedAt) {
		t.Fatalf("created_at = %q, want SQLite layout", got.CreatedAt)
	}

	if tags := queryComboString(t, got.ComboID, "tags"); tags != "[]" {
		t.Fatalf("persisted tags = %q, want []", tags)
	}
	if profile := queryComboString(t, got.ComboID, "task_profile"); profile != "{}" {
		t.Fatalf("persisted task_profile = %q, want {}", profile)
	}
	if steps := queryComboString(t, got.ComboID, "steps_json"); !strings.Contains(steps, "gpt-4o-mini") {
		t.Fatalf("persisted steps_json = %q", steps)
	}
}

func TestCreateUserComboWithAllFields(t *testing.T) {
	initComboDB(t)

	body := `{"logical_name":"smart","display_name":"Smart","description":"desc",
		"tags":["a","b"],"strategy":"round_robin","sticky_uses":5,"quick_strategy":"fastest",
		"task_profile":{"profile":"fast"},"status":"active","source":"custom",
		"steps":[{"model":"m1","step_role":"primary"},{"model":"m2"}]}`
	w := callCombo(CreateUserCombo, comboCall{
		method: http.MethodPost, target: "/combos", body: body,
		values: map[string]string{"user_id": "u1"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data ModelCombo `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	comboID := resp.Data.ComboID
	if queryComboString(t, comboID, "tags") != `["a","b"]` {
		t.Fatalf("persisted tags = %q", queryComboString(t, comboID, "tags"))
	}
	if queryComboString(t, comboID, "strategy") != "round_robin" || queryComboInt(t, comboID, "sticky_uses") != 5 {
		t.Fatal("strategy/sticky_uses not persisted")
	}
	if queryComboString(t, comboID, "quick_strategy") != "fastest" {
		t.Fatal("quick_strategy not persisted")
	}
	if queryComboString(t, comboID, "status") != "active" || queryComboString(t, comboID, "source") != "custom" {
		t.Fatal("status/source not persisted")
	}
	if body := queryComboString(t, comboID, "task_profile"); !strings.Contains(body, "fast") {
		t.Fatalf("task_profile = %q", body)
	}
}

func TestCreateUserComboDatabaseError(t *testing.T) {
	initComboDB(t)
	_ = database.DB.Close()

	w := callCombo(CreateUserCombo, comboCall{
		method: http.MethodPost, target: "/combos",
		body:   `{"logical_name":"a","steps":[{"model":"m"}]}`,
		values: map[string]string{"user_id": "u1"},
	})
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("closed db status = %d, want 500", w.Code)
	}
}

func TestUpdateUserCombo(t *testing.T) {
	initComboDB(t)
	insertCombo(t, "c1", "user", "u1", "", "mine", "draft", `[{"model":"m1"}]`)
	mustExecCombo(t, `UPDATE model_combos SET description = 'old', tags = '["old"]', quick_strategy = 'old',
		task_profile = '{"profile":"old"}' WHERE combo_id = 'c1'`)

	// Not found / invalid JSON.
	if w := callCombo(UpdateUserCombo, comboCall{
		method: http.MethodPut, target: "/combos/missing", body: `{}`,
		params: comboParam("id", "missing"), values: map[string]string{"user_id": "u1"},
	}); w.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404", w.Code)
	}
	if w := callCombo(UpdateUserCombo, comboCall{
		method: http.MethodPut, target: "/combos/c1", body: `{`,
		params: comboParam("id", "c1"), values: map[string]string{"user_id": "u1"},
	}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad json status = %d, want 400", w.Code)
	}

	// A partial update only overwrites the provided fields and keeps the rest.
	w := callCombo(UpdateUserCombo, comboCall{
		method: http.MethodPut, target: "/combos/c1", body: `{"display_name":"Renamed"}`,
		params: comboParam("id", "c1"), values: map[string]string{"user_id": "u1"},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("partial update status = %d: %s", w.Code, w.Body.String())
	}
	var partial struct {
		Data struct {
			Version       int    `json:"version"`
			DisplayName   string `json:"display_name"`
			QuickStrategy string `json:"quick_strategy"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &partial); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if partial.Data.Version != 2 || partial.Data.DisplayName != "Renamed" || partial.Data.QuickStrategy != "old" {
		t.Fatalf("unexpected partial update: %+v", partial.Data)
	}

	// Full update.
	fullBody := `{"display_name":"Full","description":"new","tags":["x","y"],"strategy":"round_robin",
		"sticky_uses":9,"quick_strategy":"fastest","task_profile":{"profile":"fast"},
		"steps":[{"model":"m2"}],"status":"active"}`
	w = callCombo(UpdateUserCombo, comboCall{
		method: http.MethodPut, target: "/combos/c1", body: fullBody,
		params: comboParam("id", "c1"), values: map[string]string{"user_id": "u1"},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("full update status = %d: %s", w.Code, w.Body.String())
	}
	if queryComboString(t, "c1", "display_name") != "Full" || queryComboString(t, "c1", "description") != "new" {
		t.Fatal("display_name/description not updated")
	}
	if queryComboString(t, "c1", "tags") != `["x","y"]` || queryComboString(t, "c1", "strategy") != "round_robin" {
		t.Fatal("tags/strategy not updated")
	}
	if queryComboInt(t, "c1", "sticky_uses") != 9 || queryComboInt(t, "c1", "version") != 3 {
		t.Fatal("sticky_uses/version not updated")
	}
	if queryComboString(t, "c1", "steps_json") != `[{"model":"m2"}]` {
		t.Fatalf("steps_json = %q", queryComboString(t, "c1", "steps_json"))
	}
}

func TestUpdateUserComboDatabaseError(t *testing.T) {
	initComboDB(t)
	insertCombo(t, "c1", "user", "u1", "", "mine", "draft", `[]`)
	mustExecCombo(t, `CREATE TRIGGER block_combo_update BEFORE UPDATE ON model_combos
		BEGIN SELECT RAISE(ABORT, 'blocked'); END`)

	w := callCombo(UpdateUserCombo, comboCall{
		method: http.MethodPut, target: "/combos/c1", body: `{"display_name":"x"}`,
		params: comboParam("id", "c1"), values: map[string]string{"user_id": "u1"},
	})
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("blocked update status = %d, want 500", w.Code)
	}
}

func TestDeleteUserCombo(t *testing.T) {
	initComboDB(t)
	insertCombo(t, "c1", "user", "u1", "", "mine", "active", `[]`)

	w := callCombo(DeleteUserCombo, comboCall{
		method: http.MethodDelete, target: "/combos/c1",
		params: comboParam("id", "c1"), values: map[string]string{"user_id": "u1"},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("delete status = %d: %s", w.Code, w.Body.String())
	}
	if status := queryComboString(t, "c1", "status"); status != "archived" {
		t.Fatalf("status = %q, want archived", status)
	}

	// A missing record returns 404.
	if w := callCombo(DeleteUserCombo, comboCall{
		method: http.MethodDelete, target: "/combos/missing",
		params: comboParam("id", "missing"), values: map[string]string{"user_id": "u1"},
	}); w.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404", w.Code)
	}

	_ = database.DB.Close()
	if w := callCombo(DeleteUserCombo, comboCall{
		method: http.MethodDelete, target: "/combos/c1",
		params: comboParam("id", "c1"), values: map[string]string{"user_id": "u1"},
	}); w.Code != http.StatusInternalServerError {
		t.Fatalf("closed db status = %d, want 500", w.Code)
	}
}

func TestListUserCombosByAdmin(t *testing.T) {
	initComboDB(t)

	// The user ID parameter is missing.
	if w := callCombo(ListUserCombosByAdmin, comboCall{method: http.MethodGet, target: "/admin/users//combos"}); w.Code != http.StatusBadRequest {
		t.Fatalf("empty id status = %d, want 400", w.Code)
	}

	insertCombo(t, "c1", "user", "u1", "", "a", "active", `[]`)
	insertCombo(t, "c2", "tenant", "u1", "t1", "b", "active", `[]`)
	insertCombo(t, "c3", "user", "u2", "", "c", "active", `[]`)

	w := callCombo(ListUserCombosByAdmin, comboCall{
		method: http.MethodGet, target: "/admin/users/u1/combos", params: comboParam("id", "u1"),
	})
	if w.Code != http.StatusOK {
		t.Fatalf("admin list status = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data []ModelCombo `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if len(resp.Data) != 2 {
		t.Fatalf("expected 2 combos for u1, got %d", len(resp.Data))
	}

	_ = database.DB.Close()
	if w := callCombo(ListUserCombosByAdmin, comboCall{
		method: http.MethodGet, target: "/admin/users/u1/combos", params: comboParam("id", "u1"),
	}); w.Code != http.StatusInternalServerError {
		t.Fatalf("closed db status = %d, want 500", w.Code)
	}
}

func TestListTenantCombos(t *testing.T) {
	initComboDB(t)
	insertCombo(t, "c-platform", "platform", "", "", "a-platform", "active", `[]`)
	insertCombo(t, "c-tenant1", "tenant", "", "t1", "b-tenant1", "active", `[]`)
	insertCombo(t, "c-tenant2", "tenant", "", "t2", "c-tenant2", "active", `[]`)
	insertCombo(t, "c-draft", "tenant", "", "t1", "d-draft", "draft", `[]`)
	insertCombo(t, "c-user", "user", "u1", "", "e-user", "active", `[]`)

	cases := []struct {
		name      string
		target    string
		wantLen   int
		wantNames []string
	}{
		{name: "默认返回平台与当前租户", target: "/combos", wantLen: 2, wantNames: []string{"a-platform", "b-tenant1"}},
		// CB-9 (2026-12-18): scope=platform used to share the empty-scope
		// branch and also return the caller's tenant combos. It now means
		// platform only, matching the parameter and the admin UI.
		{name: "scope=platform 只返回平台", target: "/combos?scope=platform", wantLen: 1, wantNames: []string{"a-platform"}},
		{name: "仅当前租户", target: "/combos?scope=tenant", wantLen: 1, wantNames: []string{"b-tenant1"}},
		{name: "未知 scope 时只按状态过滤", target: "/combos?scope=other", wantLen: 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Hand-written query to cover the various scope values at once.
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			c.Request = req
			c.Set("tenant_id", "t1")
			ListTenantCombos(c)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", w.Code, w.Body.String())
			}
			var resp struct {
				Data []ModelCombo `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode response failed: %v", err)
			}
			if len(resp.Data) != tc.wantLen {
				t.Fatalf("got %d combos, want %d: %s", len(resp.Data), tc.wantLen, w.Body.String())
			}
			names := make([]string, 0, len(resp.Data))
			for _, mc := range resp.Data {
				names = append(names, mc.LogicalName)
			}
			for _, want := range tc.wantNames {
				found := false
				for _, name := range names {
					if name == want {
						found = true
					}
				}
				if !found {
					t.Fatalf("logical_name %q not returned, got %v", want, names)
				}
			}
		})
	}

	_ = database.DB.Close()
	w := callCombo(ListTenantCombos, comboCall{method: http.MethodGet, target: "/combos"})
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("closed db status = %d, want 500", w.Code)
	}
}

func TestListOfficialTemplates(t *testing.T) {
	initComboDB(t)
	insertCombo(t, "c-platform", "platform", "", "", "official", "active", `[{"model":"m"}]`)
	insertCombo(t, "c-platform-draft", "platform", "", "", "official-draft", "draft", `[]`)
	insertCombo(t, "c-tenant", "tenant", "", "t1", "tenant", "active", `[]`)

	w := callCombo(ListOfficialTemplates, comboCall{method: http.MethodGet, target: "/combos/templates"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data []ModelCombo `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if len(resp.Data) != 1 || resp.Data[0].ComboID != "c-platform" {
		t.Fatalf("unexpected templates: %+v", resp.Data)
	}

	_ = database.DB.Close()
	if w := callCombo(ListOfficialTemplates, comboCall{method: http.MethodGet, target: "/combos/templates"}); w.Code != http.StatusInternalServerError {
		t.Fatalf("closed db status = %d, want 500", w.Code)
	}
}

func TestPublishComboRelease(t *testing.T) {
	initComboDB(t)

	// The source combo does not exist.
	if w := callCombo(PublishComboRelease, comboCall{
		method: http.MethodPost, target: "/combos/missing/releases", body: `{}`,
		params: comboParam("combo_id", "missing"), values: map[string]string{"user_id": "u1"},
	}); w.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404", w.Code)
	}

	insertCombo(t, "c1", "user", "u1", "", "mine", "active", `[{"model":"m1"}]`)
	w := callCombo(PublishComboRelease, comboCall{
		method: http.MethodPost, target: "/combos/c1/releases", body: `{"change_summary":"first release"}`,
		params: comboParam("combo_id", "c1"), values: map[string]string{"user_id": "u1"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("publish status = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data ComboRelease `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if resp.Data.Version != 2 || resp.Data.PublishedBy != "u1" || resp.Data.ChangeSummary != "first release" {
		t.Fatalf("unexpected release: %+v", resp.Data)
	}
	if !strings.Contains(resp.Data.SnapshotJSON, `"logical_name":"mine"`) {
		t.Fatalf("snapshot missing logical_name: %s", resp.Data.SnapshotJSON)
	}
	if version := queryComboInt(t, "c1", "version"); version != 2 {
		t.Fatalf("combo version = %d, want 2", version)
	}
	var releaseCount int
	if err := database.DB.QueryRow(`SELECT COUNT(*) FROM model_combo_releases WHERE combo_id = 'c1'`).Scan(&releaseCount); err != nil {
		t.Fatalf("count releases failed: %v", err)
	}
	if releaseCount != 1 {
		t.Fatalf("release count = %d, want 1", releaseCount)
	}

	// No request body and no user_id: change_summary is empty and published_by falls back to admin.
	insertCombo(t, "c2", "platform", "", "", "official", "active", `[]`)
	w = callCombo(PublishComboRelease, comboCall{
		method: http.MethodPost, target: "/combos/c2/releases", params: comboParam("combo_id", "c2"),
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("publish without body status = %d: %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if resp.Data.PublishedBy != "admin" || resp.Data.ChangeSummary != "" {
		t.Fatalf("unexpected release defaults: %+v", resp.Data)
	}

	// Returns 500 when the releases table is not writable.
	mustExecCombo(t, `DROP TABLE model_combo_releases`)
	if w := callCombo(PublishComboRelease, comboCall{
		method: http.MethodPost, target: "/combos/c1/releases", body: `{}`,
		params: comboParam("combo_id", "c1"), values: map[string]string{"user_id": "u1"},
	}); w.Code != http.StatusInternalServerError {
		t.Fatalf("dropped table status = %d, want 500", w.Code)
	}
}

func TestListComboReleases(t *testing.T) {
	initComboDB(t)
	insertCombo(t, "c1", "user", "u1", "", "mine", "active", `[]`)
	mustExecCombo(t, `INSERT INTO model_combo_releases (release_id, combo_id, version, snapshot_json, published_by, published_at, change_summary)
		VALUES ('r1', 'c1', 1, '{}', 'u1', '2026-06-01 10:00:00', 'first')`)
	mustExecCombo(t, `INSERT INTO model_combo_releases (release_id, combo_id, version, snapshot_json, published_by, published_at, change_summary)
		VALUES ('r2', 'c1', 2, '{}', 'u1', '2026-06-02 10:00:00', 'second')`)

	w := callCombo(ListComboReleases, comboCall{
		method: http.MethodGet, target: "/combos/c1/releases", params: comboParam("combo_id", "c1"),
	})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data []ComboRelease `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if len(resp.Data) != 2 || resp.Data[0].ReleaseID != "r2" {
		t.Fatalf("unexpected releases (want version desc): %+v", resp.Data)
	}

	_ = database.DB.Close()
	if w := callCombo(ListComboReleases, comboCall{
		method: http.MethodGet, target: "/combos/c1/releases", params: comboParam("combo_id", "c1"),
	}); w.Code != http.StatusInternalServerError {
		t.Fatalf("closed db status = %d, want 500", w.Code)
	}
}

func TestRollbackComboRelease(t *testing.T) {
	initComboDB(t)
	insertCombo(t, "c1", "user", "u1", "", "mine", "active", `[{"model":"current"}]`)
	mustExecCombo(t, `UPDATE model_combos SET version = 3, display_name = 'Current', description = 'current',
		tags = '["current"]', strategy = 'round_robin', sticky_uses = 5 WHERE combo_id = 'c1'`)
	snapshot := `{"display_name":"Old","description":"old","tags":"[\"old\"]","strategy":"fallback","sticky_uses":2,"status":"active","steps":[{"model":"old-model"}]}`
	mustExecCombo(t, `INSERT INTO model_combo_releases (release_id, combo_id, version, snapshot_json, published_by, published_at, change_summary)
		VALUES ('r1', 'c1', 2, ?, 'u1', '2026-06-01 10:00:00', 'snapshot')`, snapshot)

	// The release does not exist.
	if w := callCombo(RollbackComboRelease, comboCall{
		method: http.MethodPost, target: "/combos/c1/releases/missing/rollback",
		params: gin.Params{{Key: "combo_id", Value: "c1"}, {Key: "release_id", Value: "missing"}},
	}); w.Code != http.StatusNotFound {
		t.Fatalf("missing release status = %d, want 404", w.Code)
	}

	// Invalid snapshot.
	mustExecCombo(t, `INSERT INTO model_combo_releases (release_id, combo_id, version, snapshot_json, published_by, published_at, change_summary)
		VALUES ('r-bad', 'c1', 1, 'not-json', 'u1', '2026-06-01 10:00:00', 'bad')`)
	if w := callCombo(RollbackComboRelease, comboCall{
		method: http.MethodPost, target: "/combos/c1/releases/r-bad/rollback",
		params: gin.Params{{Key: "combo_id", Value: "c1"}, {Key: "release_id", Value: "r-bad"}},
	}); w.Code != http.StatusInternalServerError {
		t.Fatalf("bad snapshot status = %d, want 500", w.Code)
	}

	// Normal rollback.
	w := callCombo(RollbackComboRelease, comboCall{
		method: http.MethodPost, target: "/combos/c1/releases/r1/rollback",
		params: gin.Params{{Key: "combo_id", Value: "c1"}, {Key: "release_id", Value: "r1"}},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("rollback status = %d: %s", w.Code, w.Body.String())
	}
	if queryComboString(t, "c1", "display_name") != "Old" || queryComboString(t, "c1", "description") != "old" {
		t.Fatal("snapshot display_name/description not restored")
	}
	if queryComboString(t, "c1", "tags") != `["old"]` || queryComboString(t, "c1", "strategy") != "fallback" {
		t.Fatal("snapshot tags/strategy not restored")
	}
	if queryComboInt(t, "c1", "sticky_uses") != 2 || queryComboInt(t, "c1", "version") != 2 {
		t.Fatal("snapshot sticky_uses/version not restored")
	}
	if steps := queryComboString(t, "c1", "steps_json"); !strings.Contains(steps, "old-model") {
		t.Fatalf("steps_json = %q", steps)
	}

	// Returns 500 when updating the combo fails.
	mustExecCombo(t, `CREATE TRIGGER block_combo_update BEFORE UPDATE ON model_combos
		BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
	if w := callCombo(RollbackComboRelease, comboCall{
		method: http.MethodPost, target: "/combos/c1/releases/r1/rollback",
		params: gin.Params{{Key: "combo_id", Value: "c1"}, {Key: "release_id", Value: "r1"}},
	}); w.Code != http.StatusInternalServerError {
		t.Fatalf("blocked update status = %d, want 500", w.Code)
	}
}

func TestDeployComboToTenant(t *testing.T) {
	initComboDB(t)
	insertCombo(t, "src", "user", "u1", "", "shared", "active", `[{"model":"m1"}]`)
	mustExecCombo(t, `UPDATE model_combos SET display_name = 'Shared', description = 'd', tags = '["t"]',
		strategy = 'fallback', sticky_uses = 4 WHERE combo_id = 'src'`)

	// Invalid request.
	cases := []struct {
		name     string
		call     comboCall
		wantCode int
	}{
		{
			name: "非法 JSON",
			call: comboCall{method: http.MethodPost, target: "/combos/src/deploy", body: `{`,
				params: comboParam("combo_id", "src")},
			wantCode: http.StatusBadRequest,
		},
		{
			name: "缺少 tenant_ids",
			call: comboCall{method: http.MethodPost, target: "/combos/src/deploy", body: `{"tenant_ids":[]}`,
				params: comboParam("combo_id", "src")},
			wantCode: http.StatusBadRequest,
		},
		{
			name: "源 combo 不存在",
			call: comboCall{method: http.MethodPost, target: "/combos/missing/deploy", body: `{"tenant_ids":["t1"]}`,
				params: comboParam("combo_id", "missing")},
			wantCode: http.StatusNotFound,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if w := callCombo(DeployComboToTenant, tc.call); w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.wantCode, w.Body.String())
			}
		})
	}

	type deployResp struct {
		Message string   `json:"message"`
		IDs     []string `json:"deployed_combo_ids"`
	}

	// First deployment: creates one tenant record per tenant (created_by falls back to admin when there is no user_id).
	decodeDeploy := func(t *testing.T, w *httptest.ResponseRecorder) deployResp {
		t.Helper()
		if w.Code != http.StatusOK {
			t.Fatalf("deploy status = %d: %s", w.Code, w.Body.String())
		}
		var resp deployResp
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response failed: %v", err)
		}
		return resp
	}

	w := callCombo(DeployComboToTenant, comboCall{
		method: http.MethodPost, target: "/combos/src/deploy", body: `{"tenant_ids":["t1","t2"]}`,
		params: comboParam("combo_id", "src"),
	})
	resp := decodeDeploy(t, w)
	if len(resp.IDs) != 2 {
		t.Fatalf("expected 2 deployed combos, got %d", len(resp.IDs))
	}
	for _, id := range resp.IDs {
		if scope := queryComboString(t, id, "scope"); scope != "tenant" {
			t.Fatalf("scope = %q, want tenant", scope)
		}
		if status := queryComboString(t, id, "status"); status != "active" {
			t.Fatalf("status = %q, want active", status)
		}
		if source := queryComboString(t, id, "source"); source != "official" {
			t.Fatalf("source = %q, want official", source)
		}
		if createdBy := queryComboString(t, id, "created_by"); createdBy != "admin" {
			t.Fatalf("created_by = %q, want admin", createdBy)
		}
	}

	// Re-deploying to the same tenant reuses the existing record and bumps the version.
	w = callCombo(DeployComboToTenant, comboCall{
		method: http.MethodPost, target: "/combos/src/deploy", body: `{"tenant_ids":["t1"]}`,
		params: comboParam("combo_id", "src"), values: map[string]string{"user_id": "u9"},
	})
	resp = decodeDeploy(t, w)
	if len(resp.IDs) != 1 || resp.IDs[0] != queryComboIDForTenant(t, "t1", "shared") {
		t.Fatalf("unexpected redeploy result: %+v", resp)
	}
	if version := queryComboInt(t, resp.IDs[0], "version"); version != 2 {
		t.Fatalf("version after redeploy = %d, want 2", version)
	}

	// A failing insert skips that tenant but the call still succeeds.
	mustExecCombo(t, `CREATE TRIGGER block_tenant_insert BEFORE INSERT ON model_combos
		WHEN NEW.tenant_id = 'tenant-fail' BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
	w = callCombo(DeployComboToTenant, comboCall{
		method: http.MethodPost, target: "/combos/src/deploy", body: `{"tenant_ids":["tenant-fail"]}`,
		params: comboParam("combo_id", "src"),
	})
	resp = decodeDeploy(t, w)
	if len(resp.IDs) != 0 {
		t.Fatalf("expected 0 deployed combos on insert failure, got %d", len(resp.IDs))
	}
}

func queryComboIDForTenant(t *testing.T, tenantID, logicalName string) string {
	t.Helper()
	var comboID string
	if err := database.DB.QueryRow(
		`SELECT combo_id FROM model_combos WHERE scope = 'tenant' AND tenant_id = ? AND logical_name = ?`,
		tenantID, logicalName,
	).Scan(&comboID); err != nil {
		t.Fatalf("query tenant combo failed: %v", err)
	}
	return comboID
}

func TestListAllCombosAdmin(t *testing.T) {
	initComboDB(t)
	insertCombo(t, "c1", "user", "u1", "", "a", "active", `[]`)
	insertCombo(t, "c2", "user", "u2", "", "b", "draft", `[]`)
	insertCombo(t, "c3", "platform", "", "", "c", "active", `[]`)

	cases := []struct {
		target  string
		wantLen int
	}{
		{target: "/admin/combos", wantLen: 3},
		{target: "/admin/combos?scope=user", wantLen: 2},
		{target: "/admin/combos?status=active", wantLen: 2},
		{target: "/admin/combos?scope=user&status=active", wantLen: 1},
	}
	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			w := callCombo(ListAllCombosAdmin, comboCall{method: http.MethodGet, target: tc.target})
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", w.Code, w.Body.String())
			}
			var resp struct {
				Data []ModelCombo `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode response failed: %v", err)
			}
			if len(resp.Data) != tc.wantLen {
				t.Fatalf("got %d combos, want %d", len(resp.Data), tc.wantLen)
			}
		})
	}

	_ = database.DB.Close()
	if w := callCombo(ListAllCombosAdmin, comboCall{method: http.MethodGet, target: "/admin/combos"}); w.Code != http.StatusInternalServerError {
		t.Fatalf("closed db status = %d, want 500", w.Code)
	}
}
