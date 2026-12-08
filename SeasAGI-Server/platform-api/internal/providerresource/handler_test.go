package providerresource

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/secure"
)

func TestMain(m *testing.M) {
	// secure.EncryptString no longer has a built-in default key, so the test injects a fixed one.
	if os.Getenv("SEASAGI_DATA_KEY") == "" {
		os.Setenv("SEASAGI_DATA_KEY", "test-only-seasagi-data-key-32bytes!")
	}
	os.Exit(m.Run())
}

// initProviderDB prepares an isolated temporary SQLite database for each case.
func initProviderDB(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	database.Close()
	if err := database.Init(filepath.Join(t.TempDir(), "provider-resource.db")); err != nil {
		t.Fatalf("database init failed: %v", err)
	}
	t.Cleanup(database.Close)
}

// callProvider builds a gin.TestContext and invokes the handler directly, avoiding real routes.
func callProvider(handler gin.HandlerFunc, method, body string, params gin.Params) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	c.Request = httptest.NewRequest(method, "/channels/x/resources", reader)
	if body != "" {
		c.Request.Header.Set("Content-Type", "application/json")
	}
	c.Params = params
	handler(c)
	return w
}

func channelParams(id string) gin.Params {
	return gin.Params{{Key: "id", Value: id}}
}

func resourceParams(channelID, resourceID string) gin.Params {
	return gin.Params{{Key: "id", Value: channelID}, {Key: "resource_id", Value: resourceID}}
}

func decodeResource(t *testing.T, w *httptest.ResponseRecorder) ProviderResource {
	t.Helper()
	var r ProviderResource
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatalf("decode resource failed: %v (body=%s)", err, w.Body.String())
	}
	return r
}

// insertResource writes a single resource row to make the various query scenarios easy to set up.
func insertResource(t *testing.T, resourceID, channelID, name, encrypted string, enabled, healthy int) {
	t.Helper()
	if _, err := database.DB.Exec(
		`INSERT INTO provider_resources
		 (resource_id, channel_id, resource_name, encrypted_api_key, region, environment,
		  enabled, weight, priority, rate_limit_rpm, max_concurrency, healthy)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		resourceID, channelID, name, encrypted, "us-east-1", "production",
		enabled, 100, 0, 0, 0, healthy,
	); err != nil {
		t.Fatalf("insert resource failed: %v", err)
	}
}

// Creating a resource stores the encrypted API Key and returns all fields.
func TestCreateResource(t *testing.T) {
	initProviderDB(t)

	w := callProvider(CreateResource, http.MethodPost,
		`{"resource_name":"primary","api_key":"sk-abc","region":"us-east-1","environment":"staging","weight":50,"priority":1,"rate_limit_rpm":10,"max_concurrency":5}`,
		channelParams("ch-1"))
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", w.Code, w.Body.String())
	}
	r := decodeResource(t, w)
	if r.ResourceID == "" || r.ChannelID != "ch-1" || r.ResourceName != "primary" {
		t.Fatalf("unexpected resource identity: %+v", r)
	}
	if r.EncryptedAPIKey == "" {
		t.Fatal("expected encrypted api key to be stored")
	}
	if r.APIKey != "" {
		t.Fatalf("api key must not be echoed in plaintext, got %q", r.APIKey)
	}
	plain, err := secure.DecryptString(r.EncryptedAPIKey)
	if err != nil || plain != "sk-abc" {
		t.Fatalf("decrypt stored key = %q, %v; want sk-abc", plain, err)
	}
	if r.Region != "us-east-1" || r.Environment != "staging" {
		t.Fatalf("unexpected region/env: %+v", r)
	}
	if !r.Enabled || !r.Healthy || r.Weight != 50 || r.Priority != 1 || r.RateLimitRPM != 10 || r.MaxConcurrency != 5 {
		t.Fatalf("unexpected resource limits: %+v", r)
	}
}

// Defaults are used when environment, weight, and API Key are omitted.
func TestCreateResourceDefaults(t *testing.T) {
	initProviderDB(t)

	w := callProvider(CreateResource, http.MethodPost, `{"resource_name":"nokey"}`, channelParams("ch-def"))
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", w.Code, w.Body.String())
	}
	r := decodeResource(t, w)
	if r.Environment != "production" {
		t.Fatalf("environment = %q, want production", r.Environment)
	}
	if r.Weight != 100 {
		t.Fatalf("weight = %d, want default 100", r.Weight)
	}
	if r.EncryptedAPIKey != "" || r.APIKey != "" {
		t.Fatalf("expected empty api key, got %+v", r)
	}
}

// An invalid request body and invalid numeric parameters both return 400.
func TestCreateResourceValidationErrors(t *testing.T) {
	initProviderDB(t)

	w := callProvider(CreateResource, http.MethodPost, `{"resource_name":`, channelParams("ch-1"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid body status = %d, want 400: %s", w.Code, w.Body.String())
	}

	w = callProvider(CreateResource, http.MethodPost, `{"resource_name":"x","weight":-1}`, channelParams("ch-1"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("negative weight status = %d, want 400: %s", w.Code, w.Body.String())
	}
}

// Encryption fails when the data key is unavailable, returning 500.
func TestCreateResourceEncryptFailure(t *testing.T) {
	initProviderDB(t)
	t.Setenv("SEASAGI_DATA_KEY", "")

	w := callProvider(CreateResource, http.MethodPost, `{"resource_name":"x","api_key":"sk-x"}`, channelParams("ch-1"))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
	}
}

// A failing insert returns 500.
func TestCreateResourceDatabaseError(t *testing.T) {
	initProviderDB(t)
	if _, err := database.DB.Exec(`CREATE TRIGGER fail_insert BEFORE INSERT ON provider_resources BEGIN SELECT RAISE(ABORT, 'boom'); END;`); err != nil {
		t.Fatalf("create trigger failed: %v", err)
	}

	w := callProvider(CreateResource, http.MethodPost, `{"resource_name":"x"}`, channelParams("ch-1"))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
	}
}

// The list returns a channel's resources ordered by ascending priority and descending weight.
func TestListResources(t *testing.T) {
	initProviderDB(t)
	insertResource(t, "res-low-priority", "ch-list", "low", "", 1, 1)
	insertResource(t, "res-high-priority", "ch-list", "high", "", 1, 1)
	if _, err := database.DB.Exec(`UPDATE provider_resources SET priority = 5 WHERE resource_id = 'res-low-priority'`); err != nil {
		t.Fatalf("update priority failed: %v", err)
	}

	w := callProvider(ListResources, http.MethodGet, "", channelParams("ch-list"))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	var payload struct {
		Object string             `json:"object"`
		Data   []ProviderResource `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode list failed: %v", err)
	}
	if payload.Object != "list" || len(payload.Data) != 2 {
		t.Fatalf("unexpected list payload: %+v", payload)
	}
	if payload.Data[0].ResourceID != "res-high-priority" {
		t.Fatalf("expected priority 0 first, got %q", payload.Data[0].ResourceID)
	}

	// A non-existent channel returns an empty array rather than null.
	w = callProvider(ListResources, http.MethodGet, "", channelParams("ch-empty"))
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode empty list failed: %v", err)
	}
	if payload.Data == nil || len(payload.Data) != 0 {
		t.Fatalf("empty channel data = %+v, want empty array", payload.Data)
	}
}

// A failing query makes the list return 500.
func TestListResourcesDatabaseError(t *testing.T) {
	initProviderDB(t)
	if _, err := database.DB.Exec(`DROP TABLE provider_resources`); err != nil {
		t.Fatalf("drop table failed: %v", err)
	}

	w := callProvider(ListResources, http.MethodGet, "", channelParams("ch-1"))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
	}
}

// Fetching a single resource returns 200 on a hit and 404 on a miss.
func TestGetResource(t *testing.T) {
	initProviderDB(t)
	insertResource(t, "res-get", "ch-get", "one", "", 1, 1)

	w := callProvider(GetResource, http.MethodGet, "", resourceParams("ch-get", "res-get"))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	if got := decodeResource(t, w); got.ResourceID != "res-get" {
		t.Fatalf("resource_id = %q, want res-get", got.ResourceID)
	}

	w = callProvider(GetResource, http.MethodGet, "", resourceParams("ch-get", "missing"))
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", w.Code, w.Body.String())
	}
}

// Updating a resource can keep the original API Key and default fields.
func TestUpdateResourceKeepsExistingFields(t *testing.T) {
	initProviderDB(t)
	origCipher, err := secure.EncryptString("sk-orig")
	if err != nil {
		t.Fatalf("encrypt failed: %v", err)
	}
	insertResource(t, "res-update", "ch-update", "orig", origCipher, 1, 1)

	w := callProvider(UpdateResource, http.MethodPut,
		`{"resource_name":"renamed","region":"eu-west-1","priority":2,"rate_limit_rpm":3,"max_concurrency":4}`,
		resourceParams("ch-update", "res-update"))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	r := decodeResource(t, w)
	if r.ResourceName != "renamed" || r.Region != "eu-west-1" || r.Priority != 2 {
		t.Fatalf("unexpected updated fields: %+v", r)
	}
	if r.Environment != "production" || r.Weight != 100 {
		t.Fatalf("existing environment/weight not preserved: %+v", r)
	}
	if r.EncryptedAPIKey != origCipher {
		t.Fatal("api key should be preserved when request omits it")
	}
}

// Providing an API Key on update re-encrypts it.
func TestUpdateResourceRotatesAPIKey(t *testing.T) {
	initProviderDB(t)
	insertResource(t, "res-rotate", "ch-rotate", "orig", "", 1, 1)

	w := callProvider(UpdateResource, http.MethodPut, `{"resource_name":"orig","api_key":"sk-new"}`, resourceParams("ch-rotate", "res-rotate"))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	r := decodeResource(t, w)
	plain, err := secure.DecryptString(r.EncryptedAPIKey)
	if err != nil || plain != "sk-new" {
		t.Fatalf("decrypt rotated key = %q, %v; want sk-new", plain, err)
	}
}

// Updating a non-existent resource returns 404.
func TestUpdateResourceNotFound(t *testing.T) {
	initProviderDB(t)

	w := callProvider(UpdateResource, http.MethodPut, `{"resource_name":"x"}`, resourceParams("ch-1", "missing"))
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", w.Code, w.Body.String())
	}
}

// An invalid update body or invalid numeric parameters return 400.
func TestUpdateResourceValidationErrors(t *testing.T) {
	initProviderDB(t)
	insertResource(t, "res-bad", "ch-bad", "orig", "", 1, 1)

	w := callProvider(UpdateResource, http.MethodPut, `{"resource_name":`, resourceParams("ch-bad", "res-bad"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid body status = %d, want 400: %s", w.Code, w.Body.String())
	}

	w = callProvider(UpdateResource, http.MethodPut, `{"resource_name":"x","max_concurrency":-2}`, resourceParams("ch-bad", "res-bad"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("negative limit status = %d, want 400: %s", w.Code, w.Body.String())
	}
}

// An encryption failure on update returns 500.
func TestUpdateResourceEncryptFailure(t *testing.T) {
	initProviderDB(t)
	insertResource(t, "res-enc", "ch-enc", "orig", "", 1, 1)
	t.Setenv("SEASAGI_DATA_KEY", "")

	w := callProvider(UpdateResource, http.MethodPut, `{"resource_name":"x","api_key":"sk-x"}`, resourceParams("ch-enc", "res-enc"))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
	}
}

// A failing update statement returns 500.
func TestUpdateResourceDatabaseError(t *testing.T) {
	initProviderDB(t)
	insertResource(t, "res-dberr", "ch-dberr", "orig", "", 1, 1)
	if _, err := database.DB.Exec(`CREATE TRIGGER fail_update BEFORE UPDATE ON provider_resources BEGIN SELECT RAISE(ABORT, 'boom'); END;`); err != nil {
		t.Fatalf("create trigger failed: %v", err)
	}

	w := callProvider(UpdateResource, http.MethodPut, `{"resource_name":"x"}`, resourceParams("ch-dberr", "res-dberr"))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
	}
}

// Deleting a resource returns deleted=true and removes the record.
func TestDeleteResource(t *testing.T) {
	initProviderDB(t)
	insertResource(t, "res-del", "ch-del", "one", "", 1, 1)

	w := callProvider(DeleteResource, http.MethodDelete, "", resourceParams("ch-del", "res-del"))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	var payload map[string]bool
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode delete response failed: %v", err)
	}
	if !payload["deleted"] {
		t.Fatalf("deleted = false: %s", w.Body.String())
	}
	var count int
	if err := database.DB.QueryRow(`SELECT COUNT(*) FROM provider_resources WHERE resource_id = ?`, "res-del").Scan(&count); err != nil {
		t.Fatalf("count query failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("resource not deleted, count = %d", count)
	}
}

// A failing delete statement returns 500.
func TestDeleteResourceDatabaseError(t *testing.T) {
	initProviderDB(t)
	insertResource(t, "res-delfail", "ch-delfail", "one", "", 1, 1)
	if _, err := database.DB.Exec(`CREATE TRIGGER fail_delete BEFORE DELETE ON provider_resources BEGIN SELECT RAISE(ABORT, 'boom'); END;`); err != nil {
		t.Fatalf("create trigger failed: %v", err)
	}

	w := callProvider(DeleteResource, http.MethodDelete, "", resourceParams("ch-delfail", "res-delfail"))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
	}
}

// Healthy usable resources are parsed and their API Key decrypted.
func TestResolveResource(t *testing.T) {
	initProviderDB(t)
	cipher, err := secure.EncryptString("sk-resolve")
	if err != nil {
		t.Fatalf("encrypt failed: %v", err)
	}
	insertResource(t, "res-ok", "ch-ok", "one", cipher, 1, 1)

	w := callProvider(ResolveResource, http.MethodGet, "", channelParams("ch-ok"))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	r := decodeResource(t, w)
	if r.ResourceID != "res-ok" || r.APIKey != "sk-resolve" {
		t.Fatalf("unexpected resolved resource: %+v", r)
	}
	if r.CooldownUntil != nil || r.LastCheck != nil {
		t.Fatalf("expected nil cooldown/last_check, got %+v", r)
	}
}

// A resource whose cooldown has ended and that has been checked carries its time fields.
func TestResolveResourceWithTimestamps(t *testing.T) {
	initProviderDB(t)
	insertResource(t, "res-ts", "ch-ts", "one", "", 1, 1)
	if _, err := database.DB.Exec(
		`UPDATE provider_resources SET cooldown_until = datetime('now','-1 hour'), last_check = datetime('now') WHERE resource_id = 'res-ts'`,
	); err != nil {
		t.Fatalf("update timestamps failed: %v", err)
	}

	w := callProvider(ResolveResource, http.MethodGet, "", channelParams("ch-ts"))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	r := decodeResource(t, w)
	if r.CooldownUntil == nil || r.LastCheck == nil {
		t.Fatalf("expected cooldown/last_check pointers, got %+v", r)
	}
	if time.Since(*r.LastCheck) > time.Hour {
		t.Fatalf("last_check = %v, unexpected", *r.LastCheck)
	}
}

// Resources in cooldown, disabled, or unavailable are not selected.
func TestResolveResourceNoAvailable(t *testing.T) {
	initProviderDB(t)

	// Empty table
	w := callProvider(ResolveResource, http.MethodGet, "", channelParams("ch-none"))
	if w.Code != http.StatusNotFound {
		t.Fatalf("empty table status = %d, want 404: %s", w.Code, w.Body.String())
	}

	// In cooldown
	insertResource(t, "res-cooldown", "ch-cooldown", "one", "", 1, 1)
	if _, err := database.DB.Exec(
		`UPDATE provider_resources SET cooldown_until = datetime('now','+1 hour') WHERE resource_id = 'res-cooldown'`,
	); err != nil {
		t.Fatalf("update cooldown failed: %v", err)
	}
	w = callProvider(ResolveResource, http.MethodGet, "", channelParams("ch-cooldown"))
	if w.Code != http.StatusNotFound {
		t.Fatalf("cooldown status = %d, want 404: %s", w.Code, w.Body.String())
	}

	// Disabled
	insertResource(t, "res-disabled", "ch-disabled", "one", "", 0, 1)
	w = callProvider(ResolveResource, http.MethodGet, "", channelParams("ch-disabled"))
	if w.Code != http.StatusNotFound {
		t.Fatalf("disabled status = %d, want 404: %s", w.Code, w.Body.String())
	}
}

// When the API Key cannot be decrypted the resource is still returned, but without plaintext.
func TestResolveResourceDecryptFailure(t *testing.T) {
	initProviderDB(t)
	insertResource(t, "res-badkey", "ch-badkey", "one", "not-valid-cipher", 1, 1)

	w := callProvider(ResolveResource, http.MethodGet, "", channelParams("ch-badkey"))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	if r := decodeResource(t, w); r.APIKey != "" {
		t.Fatalf("api_key = %q, want empty on decrypt failure", r.APIKey)
	}
}

// Numeric parameter validation: any negative number should be rejected.
func TestValidateLimits(t *testing.T) {
	if err := validateLimits(CreateResourceRequest{}); err != nil {
		t.Fatalf("zero request should be valid: %v", err)
	}
	negatives := []CreateResourceRequest{
		{Weight: -1},
		{Priority: -1},
		{RateLimitRPM: -1},
		{MaxConcurrency: -1},
	}
	for _, req := range negatives {
		if err := validateLimits(req); err == nil {
			t.Fatalf("request %+v should be rejected", req)
		}
	}
}

// generateID returns 32 hex characters and never repeats.
func TestGenerateID(t *testing.T) {
	a, b := generateID(), generateID()
	if len(a) != 32 || len(b) != 32 {
		t.Fatalf("id length = %d/%d, want 32", len(a), len(b))
	}
	if a == b {
		t.Fatal("generateID returned duplicate ids")
	}
}
