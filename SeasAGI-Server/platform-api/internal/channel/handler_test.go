package channel

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/secure"
)

// initChannelDB prepares an isolated temporary SQLite database for each case.
func initChannelDB(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if err := database.Init(filepath.Join(t.TempDir(), "channel-handler.db")); err != nil {
		t.Fatalf("database init failed: %v", err)
	}
	t.Cleanup(database.Close)
}

// testChannelHandler builds the handler the same way cmd/root.go wires it.
func testChannelHandler() *Handler {
	return NewHandler(NewRepository(database.Writer))
}

type channelCall struct {
	method string
	target string
	body   string
	params gin.Params
}

// callHandler builds a gin.TestContext and invokes the handler directly, avoiding real routes.
func callHandler(handler gin.HandlerFunc, call channelCall) *httptest.ResponseRecorder {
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
	handler(c)
	return w
}

func channelParam(id string) gin.Params {
	return gin.Params{{Key: "id", Value: id}}
}

func mustExecChannel(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := database.DB.Exec(query, args...); err != nil {
		t.Fatalf("exec failed: %v (query=%s)", err, query)
	}
}

func decodeChannels(t *testing.T, w *httptest.ResponseRecorder) []Channel {
	t.Helper()
	var resp struct {
		Object string    `json:"object"`
		Data   []Channel `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v (body=%s)", err, w.Body.String())
	}
	return resp.Data
}

// The free channel seed data must be complete and usable, and ListFreeChannels returns it unchanged.
func TestListFreeChannels(t *testing.T) {
	seeds := freeChannelSeeds()
	if len(seeds) == 0 {
		t.Fatal("free channel seeds should not be empty")
	}
	seen := map[string]struct{}{}
	for _, seed := range seeds {
		if seed.ProviderID == "" || seed.DisplayName == "" || seed.BaseURL == "" || seed.AuthType == "" {
			t.Fatalf("incomplete seed: %+v", seed)
		}
		if len(seed.Models) == 0 {
			t.Fatalf("seed %s has no models", seed.ProviderID)
		}
		if _, ok := seen[seed.ProviderID]; ok {
			t.Fatalf("duplicate provider id %s", seed.ProviderID)
		}
		seen[seed.ProviderID] = struct{}{}
	}

	w := callHandler(ListFreeChannels, channelCall{method: http.MethodGet, target: "/channels/free"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Object string            `json:"object"`
		Data   []FreeChannelSeed `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if resp.Object != "list" || len(resp.Data) != len(seeds) {
		t.Fatalf("unexpected response: object=%q len=%d", resp.Object, len(resp.Data))
	}
}

func TestListChannelsEmpty(t *testing.T) {
	initChannelDB(t)
	w := callHandler(testChannelHandler().ListChannels, channelCall{method: http.MethodGet, target: "/channels"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if w.Body.String() != `{"data":[],"object":"list"}` {
		t.Fatalf("empty list body = %s", w.Body.String())
	}
}

func TestCreateChannelValidation(t *testing.T) {
	initChannelDB(t)
	cases := []struct {
		name     string
		body     string
		wantCode int
	}{
		{name: "非法 JSON", body: `{`, wantCode: http.StatusBadRequest},
		{name: "缺少 channel_id", body: `{"provider_type":"openai","display_name":"D","base_url":"https://x"}`, wantCode: http.StatusBadRequest},
		{name: "缺少 provider_type", body: `{"channel_id":"c1","display_name":"D","base_url":"https://x"}`, wantCode: http.StatusBadRequest},
		{name: "缺少 display_name", body: `{"channel_id":"c1","provider_type":"openai","base_url":"https://x"}`, wantCode: http.StatusBadRequest},
		{name: "缺少 base_url", body: `{"channel_id":"c1","provider_type":"openai","display_name":"D"}`, wantCode: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := callHandler(testChannelHandler().CreateChannel, channelCall{method: http.MethodPost, target: "/channels", body: tc.body})
			if w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.wantCode, w.Body.String())
			}
		})
	}

	// Creating the same channel_id twice returns 409.
	body := `{"channel_id":"dup","provider_type":"openai","display_name":"D","base_url":"https://x"}`
	if w := callHandler(testChannelHandler().CreateChannel, channelCall{method: http.MethodPost, target: "/channels", body: body}); w.Code != http.StatusCreated {
		t.Fatalf("first create status = %d: %s", w.Code, w.Body.String())
	}
	if w := callHandler(testChannelHandler().CreateChannel, channelCall{method: http.MethodPost, target: "/channels", body: body}); w.Code != http.StatusConflict {
		t.Fatalf("duplicate create status = %d, want 409", w.Code)
	}
}

func TestCreateChannelDefaultsAndModels(t *testing.T) {
	initChannelDB(t)
	body := `{"channel_id":"c1","provider_type":"openai","display_name":"OpenAI","base_url":"https://api.openai.com",
		"enabled":false,"sort_order":3,
		"models":[{"model_id":"gpt-4o","model_name":"GPT-4o"},{"model_id":"tts-1","model_name":"TTS","capability":"audio"}]}`
	w := callHandler(testChannelHandler().CreateChannel, channelCall{method: http.MethodPost, target: "/channels", body: body})
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}

	var ch Channel
	if err := json.Unmarshal(w.Body.Bytes(), &ch); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if ch.ChannelType != "platform" || ch.Enabled || ch.SortOrder != 3 || ch.Weight != 100 {
		t.Fatalf("unexpected channel: %+v", ch)
	}
	if len(ch.Models) != 2 {
		t.Fatalf("expected 2 models, got %+v", ch.Models)
	}
	capabilities := map[string]string{}
	for _, m := range ch.Models {
		capabilities[m.ModelID] = m.Capability
	}
	if capabilities["gpt-4o"] != "chat" || capabilities["tts-1"] != "audio" {
		t.Fatalf("unexpected capabilities: %+v", capabilities)
	}

	// Re-creating a model with the same name is ignored by INSERT OR IGNORE and the list keeps the existing rows.
	w = callHandler(testChannelHandler().ListChannels, channelCall{method: http.MethodGet, target: "/channels"})
	list := decodeChannels(t, w)
	if len(list) != 1 || len(list[0].Models) != 2 {
		t.Fatalf("unexpected list: %+v", list)
	}
	if list[0].EncryptedAPIKey != "" {
		t.Fatal("encrypted api key must not be exposed in list")
	}
}

func TestCreateChannelAPIKeyEncryption(t *testing.T) {
	initChannelDB(t)
	key := "test-only-seasagi-data-key-32bytes!"
	t.Setenv("SEASAGI_DATA_KEY", key)

	body := `{"channel_id":"c-key","provider_type":"openai","display_name":"D","base_url":"https://x","api_key":"sk-secret"}`
	if w := callHandler(testChannelHandler().CreateChannel, channelCall{method: http.MethodPost, target: "/channels", body: body}); w.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", w.Code, w.Body.String())
	}
	var encrypted string
	if err := database.DB.QueryRow(`SELECT encrypted_api_key FROM channel_strategies WHERE channel_id = 'c-key'`).Scan(&encrypted); err != nil {
		t.Fatalf("query strategy failed: %v", err)
	}
	if encrypted == "" {
		t.Fatal("encrypted api key should be stored")
	}
	plain, err := secure.DecryptString(encrypted)
	if err != nil || plain != "sk-secret" {
		t.Fatalf("decrypt api key failed: plain=%q err=%v", plain, err)
	}

	// Encryption failure rejects the whole create (fail-closed, per the shared-secure
	// refactor): a channel whose credential was silently dropped would be created
	// successfully yet unable to authenticate upstream. Nothing is saved at all.
	t.Setenv("SEASAGI_DATA_KEY", "too-short")
	body = `{"channel_id":"c-nokey","provider_type":"openai","display_name":"D","base_url":"https://x","api_key":"sk-secret"}`
	if w := callHandler(testChannelHandler().CreateChannel, channelCall{method: http.MethodPost, target: "/channels", body: body}); w.Code != http.StatusInternalServerError {
		t.Fatalf("create without key status = %d: %s", w.Code, w.Body.String())
	}
	var count int
	if err := database.DB.QueryRow(`SELECT COUNT(*) FROM channel_strategies WHERE channel_id = 'c-nokey'`).Scan(&count); err != nil {
		t.Fatalf("count strategy failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("strategy rows = %d, want 0", count)
	}
	if err := database.DB.QueryRow(`SELECT COUNT(*) FROM channels WHERE channel_id = 'c-nokey'`).Scan(&count); err != nil {
		t.Fatalf("count channel failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("channel rows = %d, want 0", count)
	}
}

func TestGetChannel(t *testing.T) {
	initChannelDB(t)
	mustExecChannel(t, `INSERT INTO channels (channel_id, provider_type, display_name, base_url, enabled, sort_order)
		VALUES ('c1', 'openai', 'OpenAI', 'https://x', 1, 0)`)
	mustExecChannel(t, `INSERT INTO channel_models (channel_id, model_id, model_name, capability)
		VALUES ('c1', 'm1', 'M1', 'chat')`)
	mustExecChannel(t, `INSERT INTO channel_strategies (channel_id, encrypted_api_key) VALUES ('c1', 'ciphertext')`)

	w := callHandler(testChannelHandler().GetChannel, channelCall{method: http.MethodGet, target: "/channels/c1", params: channelParam("c1")})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var ch Channel
	if err := json.Unmarshal(w.Body.Bytes(), &ch); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if ch.ChannelID != "c1" || !ch.Enabled || len(ch.Models) != 1 || ch.Models[0].ModelID != "m1" {
		t.Fatalf("unexpected channel: %+v", ch)
	}
	if ch.EncryptedAPIKey != "" {
		t.Fatal("encrypted api key must not be exposed in detail response")
	}

	if w := callHandler(testChannelHandler().GetChannel, channelCall{method: http.MethodGet, target: "/channels/missing", params: channelParam("missing")}); w.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404", w.Code)
	}
}

func TestUpdateChannel(t *testing.T) {
	initChannelDB(t)
	mustExecChannel(t, `INSERT INTO channels (channel_id, provider_type, display_name, base_url, enabled, sort_order)
		VALUES ('c1', 'openai', 'OpenAI', 'https://x', 1, 0)`)
	mustExecChannel(t, `INSERT INTO channel_models (channel_id, model_id, model_name, capability)
		VALUES ('c1', 'm1', 'M1', 'chat')`)

	// Invalid JSON / not found.
	if w := callHandler(testChannelHandler().UpdateChannel, channelCall{method: http.MethodPut, target: "/channels/c1", body: `{`, params: channelParam("c1")}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad json status = %d, want 400", w.Code)
	}
	if w := callHandler(testChannelHandler().UpdateChannel, channelCall{method: http.MethodPut, target: "/channels/missing", body: `{}`, params: channelParam("missing")}); w.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404", w.Code)
	}

	// Partial update: only display_name and enabled change; models and other fields stay intact.
	w := callHandler(testChannelHandler().UpdateChannel, channelCall{
		method: http.MethodPut, target: "/channels/c1", body: `{"display_name":"Renamed","enabled":false}`,
		params: channelParam("c1"),
	})
	if w.Code != http.StatusOK {
		t.Fatalf("update status = %d: %s", w.Code, w.Body.String())
	}
	var ch Channel
	if err := json.Unmarshal(w.Body.Bytes(), &ch); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if ch.DisplayName != "Renamed" || ch.Enabled || ch.ProviderType != "openai" || len(ch.Models) != 1 {
		t.Fatalf("unexpected partial update: %+v", ch)
	}

	// Full update: replace the models and update the API Key.
	t.Setenv("SEASAGI_DATA_KEY", "test-only-seasagi-data-key-32bytes!")
	w = callHandler(testChannelHandler().UpdateChannel, channelCall{
		method: http.MethodPut, target: "/channels/c1",
		body: `{"channel_type":"user","provider_type":"azure","display_name":"Az","base_url":"https://az",
			"enabled":true,"sort_order":7,"api_key":"sk-new",
			"models":[{"model_id":"m2","model_name":"M2"},{"model_id":"m3","model_name":"M3","capability":"image"}]}`,
		params: channelParam("c1"),
	})
	if w.Code != http.StatusOK {
		t.Fatalf("full update status = %d: %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &ch); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if ch.ChannelType != "user" || ch.ProviderType != "azure" || !ch.Enabled || ch.SortOrder != 7 {
		t.Fatalf("unexpected full update: %+v", ch)
	}
	if len(ch.Models) != 2 {
		t.Fatalf("expected 2 models after replace, got %+v", ch.Models)
	}
	var encrypted string
	if err := database.DB.QueryRow(`SELECT encrypted_api_key FROM channel_strategies WHERE channel_id = 'c1'`).Scan(&encrypted); err != nil {
		t.Fatalf("query strategy failed: %v", err)
	}
	if plain, err := secure.DecryptString(encrypted); err != nil || plain != "sk-new" {
		t.Fatalf("updated api key not decryptable: plain=%q err=%v", plain, err)
	}

	// Clearing the model list (an explicit [] deletes all models).
	w = callHandler(testChannelHandler().UpdateChannel, channelCall{method: http.MethodPut, target: "/channels/c1", body: `{"models":[]}`, params: channelParam("c1")})
	if w.Code != http.StatusOK {
		t.Fatalf("clear models status = %d: %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &ch); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if len(ch.Models) != 0 {
		t.Fatalf("models should be empty, got %+v", ch.Models)
	}
}

func TestUpdateChannelDatabaseError(t *testing.T) {
	initChannelDB(t)
	mustExecChannel(t, `INSERT INTO channels (channel_id, provider_type, display_name, base_url, enabled, sort_order)
		VALUES ('c1', 'openai', 'OpenAI', 'https://x', 1, 0)`)
	mustExecChannel(t, `CREATE TRIGGER block_channel_update BEFORE UPDATE ON channels
		BEGIN SELECT RAISE(ABORT, 'blocked'); END`)

	w := callHandler(testChannelHandler().UpdateChannel, channelCall{method: http.MethodPut, target: "/channels/c1", body: `{"display_name":"x"}`, params: channelParam("c1")})
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("blocked update status = %d, want 500", w.Code)
	}
}

func TestDeleteChannel(t *testing.T) {
	initChannelDB(t)
	mustExecChannel(t, `INSERT INTO channels (channel_id, provider_type, display_name, base_url, enabled, sort_order)
		VALUES ('c1', 'openai', 'OpenAI', 'https://x', 1, 0)`)
	mustExecChannel(t, `INSERT INTO channel_models (channel_id, model_id, model_name, capability)
		VALUES ('c1', 'm1', 'M1', 'chat')`)

	w := callHandler(testChannelHandler().DeleteChannel, channelCall{method: http.MethodDelete, target: "/channels/c1", params: channelParam("c1")})
	if w.Code != http.StatusOK {
		t.Fatalf("delete status = %d: %s", w.Code, w.Body.String())
	}
	var count int
	if err := database.DB.QueryRow(`SELECT COUNT(*) FROM channel_models WHERE channel_id = 'c1'`).Scan(&count); err != nil {
		t.Fatalf("count models failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("channel_models rows = %d, want 0", count)
	}
	if w := callHandler(testChannelHandler().DeleteChannel, channelCall{method: http.MethodDelete, target: "/channels/c1", params: channelParam("c1")}); w.Code != http.StatusNotFound {
		t.Fatalf("second delete status = %d, want 404", w.Code)
	}

	// Returns 500 when the database is unavailable.
	_ = database.DB.Close()
	if w := callHandler(testChannelHandler().DeleteChannel, channelCall{method: http.MethodDelete, target: "/channels/c1", params: channelParam("c1")}); w.Code != http.StatusInternalServerError {
		t.Fatalf("closed db status = %d, want 500", w.Code)
	}
}

func TestListChannelsWithStrategy(t *testing.T) {
	initChannelDB(t)
	mustExecChannel(t, `INSERT INTO channels (channel_id, provider_type, display_name, base_url, enabled, sort_order)
		VALUES ('c1', 'openai', 'C1', 'https://x', 1, 5)`)
	mustExecChannel(t, `INSERT INTO channels (channel_id, provider_type, display_name, base_url, enabled, sort_order)
		VALUES ('c2', 'azure', 'C2', 'https://y', 0, 1)`)
	mustExecChannel(t, `INSERT INTO channel_strategies (channel_id, weight, priority, gray_percent, read_only, encrypted_api_key)
		VALUES ('c2', 50, 0, 10, 1, 'ciphertext')`)

	w := callHandler(testChannelHandler().ListChannels, channelCall{method: http.MethodGet, target: "/channels"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	list := decodeChannels(t, w)
	if len(list) != 2 {
		t.Fatalf("expected 2 channels, got %d", len(list))
	}
	// Ordering: c2 has priority=0, while c1 falls back to sort_order=5 when it has no policy.
	if list[0].ChannelID != "c2" || list[1].ChannelID != "c1" {
		t.Fatalf("unexpected order: %s, %s", list[0].ChannelID, list[1].ChannelID)
	}
	c2 := list[0]
	if c2.Weight != 50 || c2.Priority != 0 || c2.GrayPercent != 10 || !c2.ReadOnly || c2.Enabled {
		t.Fatalf("unexpected strategy mapping: %+v", c2)
	}
	if c2.EncryptedAPIKey != "" {
		t.Fatal("encrypted api key must not be exposed in list")
	}
	if list[1].Weight != 100 || list[1].Priority != 0 || list[1].ReadOnly || !list[1].Enabled {
		t.Fatalf("unexpected defaults for channel without strategy: %+v", list[1])
	}

	_ = database.DB.Close()
	if w := callHandler(testChannelHandler().ListChannels, channelCall{method: http.MethodGet, target: "/channels"}); w.Code != http.StatusInternalServerError {
		t.Fatalf("closed db status = %d, want 500", w.Code)
	}
}

func TestInternalChannelSnapshot(t *testing.T) {
	initChannelDB(t)
	mustExecChannel(t, `INSERT INTO channels (channel_id, provider_type, display_name, base_url, enabled, sort_order)
		VALUES ('c1', 'openai', 'OpenAI', 'https://x', 1, 2)`)
	mustExecChannel(t, `INSERT INTO channels (channel_id, provider_type, display_name, base_url, enabled, sort_order)
		VALUES ('c2', 'azure', 'Azure', 'https://y', 0, 1)`)
	mustExecChannel(t, `INSERT INTO channel_models (channel_id, model_id, model_name, capability)
		VALUES ('c1', 'm2', 'M2', 'chat')`)
	mustExecChannel(t, `INSERT INTO channel_models (channel_id, model_id, model_name, capability)
		VALUES ('c1', 'm1', 'M1', 'chat')`)
	mustExecChannel(t, `INSERT INTO channel_strategies (channel_id, encrypted_api_key) VALUES ('c1', 'ciphertext')`)

	w := callHandler(testChannelHandler().InternalChannelSnapshot, channelCall{method: http.MethodGet, target: "/internal/channels"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "encrypted_api_key") {
		t.Fatalf("snapshot must not contain credential field: %s", w.Body.String())
	}
	var resp struct {
		Data []ChannelSnapshot `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if len(resp.Data) != 2 {
		t.Fatalf("expected 2 snapshots, got %d", len(resp.Data))
	}
	byID := map[string]ChannelSnapshot{}
	for _, snap := range resp.Data {
		byID[snap.ChannelID] = snap
	}
	if got := byID["c1"]; !got.Enabled || got.ProviderType != "openai" || got.SortOrder != 2 {
		t.Fatalf("unexpected c1 snapshot: %+v", got)
	}
	if models := byID["c1"].Models; len(models) != 2 || models[0] != "m1" || models[1] != "m2" {
		t.Fatalf("unexpected c1 models: %+v", models)
	}
	if models := byID["c2"].Models; len(models) != 0 {
		t.Fatalf("c2 should have no models, got %+v", models)
	}

	_ = database.DB.Close()
	if w := callHandler(testChannelHandler().InternalChannelSnapshot, channelCall{method: http.MethodGet, target: "/internal/channels"}); w.Code != http.StatusInternalServerError {
		t.Fatalf("closed db status = %d, want 500", w.Code)
	}
}

// After the database is closed, the internal query helpers must return errors instead of panicking.
func TestFetchHelpersDatabaseError(t *testing.T) {
	initChannelDB(t)
	_ = database.DB.Close()

	if _, err := fetchAllChannels(); err == nil {
		t.Fatal("fetchAllChannels should fail when db is closed")
	}
	repo := NewRepository(database.Writer)
	if _, err := repo.Get(context.Background(), "c1"); err == nil {
		t.Fatal("Repository.Get should fail when db is closed")
	}
	if _, err := repo.models(context.Background(), "c1"); err == nil {
		t.Fatal("Repository.models should fail when db is closed")
	}
}
