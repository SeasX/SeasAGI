package relay

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/channel"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/trace"
)

// errReader always returns an error, covering the read-failure branch.
type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

// failingWriter's Write always fails, covering the streaming write-failure branch.
type failingWriter struct{ header http.Header }

func (w *failingWriter) Header() http.Header {
	if w.header == nil {
		w.header = http.Header{}
	}
	return w.header
}
func (w *failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }
func (w *failingWriter) WriteHeader(int)           {}

func newTestStore(t *testing.T) *channel.Store {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	s, err := channel.NewStore()
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func useChannelStore(t *testing.T, s *channel.Store) {
	t.Helper()
	old := channelStore
	SetChannelStore(s)
	t.Cleanup(func() { channelStore = old })
}

func newTestContext(method, target string, body io.Reader) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, body)
	return c, w
}

func decodeJSON(t *testing.T, body []byte) map[string]interface{} {
	t.Helper()
	var out map[string]interface{}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode response %q failed: %v", string(body), err)
	}
	return out
}

func TestChatCompletionsRejectsOversizedBody(t *testing.T) {
	old := maxJSONBodyBytes
	maxJSONBodyBytes = 8
	t.Cleanup(func() { maxJSONBodyBytes = old })

	useChannelStore(t, nil)
	c, w := newTestContext("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gpt","messages":[]}`))
	ChatCompletions(c)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", w.Code)
	}
}

func TestChatCompletionsRejectsUnreadableBody(t *testing.T) {
	useChannelStore(t, nil)
	c, w := newTestContext("POST", "/v1/chat/completions", errReader{})
	ChatCompletions(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestChatCompletionsRejectsInvalidJSON(t *testing.T) {
	useChannelStore(t, nil)
	c, w := newTestContext("POST", "/v1/chat/completions", strings.NewReader(`{not-json`))
	ChatCompletions(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if !strings.Contains(w.Body.String(), "invalid request body") {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestChatCompletionsWithoutStore(t *testing.T) {
	useChannelStore(t, nil)
	c, w := newTestContext("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gpt","messages":[]}`))
	ChatCompletions(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if !strings.Contains(w.Body.String(), "no available upstream channel") {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestChatCompletionsUnresolvableModel(t *testing.T) {
	store := newTestStore(t)
	store.AddChannel(channel.Channel{ChannelID: "ch_1", Enabled: true, Models: []string{"other"}, Health: channel.HealthStatus{Healthy: true}})
	useChannelStore(t, store)

	c, w := newTestContext("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gpt","messages":[]}`))
	ChatCompletions(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestChatCompletionsDisabledChannelFallsThrough(t *testing.T) {
	store := newTestStore(t)
	store.AddChannel(channel.Channel{ChannelID: "ch_dis", Enabled: false, Models: []string{"gpt"}, Health: channel.HealthStatus{Healthy: true}})
	useChannelStore(t, store)

	c, w := newTestContext("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gpt","messages":[]}`))
	ChatCompletions(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestChatCompletionsDirectChannelSuccess(t *testing.T) {
	var gotAuth, gotTrace string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotTrace = r.Header.Get("X-Trace-Id")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "upstream=secret")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	store := newTestStore(t)
	store.AddChannel(channel.Channel{
		ChannelID: "ch_1", BaseURL: srv.URL, APIKey: "sk-up", Enabled: true,
		Health: channel.HealthStatus{Healthy: true},
	})
	useChannelStore(t, store)

	c, w := newTestContext("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gpt","messages":[]}`))
	c.Set("channel_id", "ch_1")
	c.Set("user_id", "u1")
	c.Set("trace_id", "trace-1")
	ChatCompletions(c)

	if w.Code != http.StatusOK || w.Body.String() != `{"ok":true}` {
		t.Fatalf("unexpected response: %d %q", w.Code, w.Body.String())
	}
	if gotAuth != "Bearer sk-up" {
		t.Fatalf("Authorization = %q, want bearer api key", gotAuth)
	}
	if gotTrace != "trace-1" {
		t.Fatalf("X-Trace-Id = %q", gotTrace)
	}
	if w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("allowed header not forwarded: %v", w.Header())
	}
	if w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("sensitive header leaked: %v", w.Header())
	}
	ch, _ := store.GetChannel("ch_1")
	if !ch.Health.Healthy {
		t.Fatalf("successful request should keep channel healthy: %+v", ch.Health)
	}
}

func TestChatCompletionsResolvesMappingAndRewritesModel(t *testing.T) {
	var upstreamModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &payload)
		upstreamModel = payload.Model
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	store := newTestStore(t)
	store.AddChannel(channel.Channel{
		ChannelID: "ch_real", BaseURL: srv.URL, Enabled: true,
		Models: []string{"real-model"}, Health: channel.HealthStatus{Healthy: true},
	})
	store.AddMapping(channel.ModelMapping{LogicalModel: "alias-model", ChannelID: "ch_real", UpstreamModel: "real-model"})
	useChannelStore(t, store)

	c, w := newTestContext("POST", "/v1/chat/completions", strings.NewReader(`{"model":"alias-model","messages":[]}`))
	ChatCompletions(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if upstreamModel != "real-model" {
		t.Fatalf("upstream model = %q, want real-model", upstreamModel)
	}
	if got := c.GetString("channel_id"); got != "ch_real" {
		t.Fatalf("resolved channel_id = %q, want ch_real", got)
	}
}

func TestChatCompletionsUpstreamUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := srv.URL
	srv.Close()

	store := newTestStore(t)
	store.AddChannel(channel.Channel{ChannelID: "ch_1", BaseURL: deadURL, Enabled: true, Health: channel.HealthStatus{Healthy: true}})
	useChannelStore(t, store)

	c, w := newTestContext("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gpt","messages":[]}`))
	c.Set("channel_id", "ch_1")
	ChatCompletions(c)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", w.Code)
	}
	ch, _ := store.GetChannel("ch_1")
	if ch.Health.Healthy || ch.Health.ConsecFail != 1 || ch.Health.Error == "" {
		t.Fatalf("channel health not marked failed: %+v", ch.Health)
	}
}

func TestChatCompletionsUpstream5xxMarksUnhealthy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	store := newTestStore(t)
	store.AddChannel(channel.Channel{ChannelID: "ch_1", BaseURL: srv.URL, Enabled: true, Health: channel.HealthStatus{Healthy: true}})
	useChannelStore(t, store)

	c, w := newTestContext("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gpt","messages":[]}`))
	c.Set("channel_id", "ch_1")
	ChatCompletions(c)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	ch, _ := store.GetChannel("ch_1")
	if ch.Health.Healthy || ch.Health.ConsecFail != 1 || ch.Health.StatusCode != http.StatusInternalServerError {
		t.Fatalf("channel health not marked failed: %+v", ch.Health)
	}
}

func TestChatCompletions4xxDoesNotAffectHealth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	store := newTestStore(t)
	store.AddChannel(channel.Channel{ChannelID: "ch_1", BaseURL: srv.URL, Enabled: true, Health: channel.HealthStatus{Healthy: true}})
	useChannelStore(t, store)

	c, w := newTestContext("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gpt","messages":[]}`))
	c.Set("channel_id", "ch_1")
	ChatCompletions(c)

	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", w.Code)
	}
	ch, _ := store.GetChannel("ch_1")
	if !ch.Health.Healthy || ch.Health.ConsecFail != 0 {
		t.Fatalf("4xx must not change health: %+v", ch.Health)
	}
}

func TestChatCompletionsStreamSuccess(t *testing.T) {
	const payload = "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(payload))
		w.(http.Flusher).Flush()
	}))
	defer srv.Close()

	store := newTestStore(t)
	store.AddChannel(channel.Channel{ChannelID: "ch_1", BaseURL: srv.URL, Enabled: true, Health: channel.HealthStatus{Healthy: true}})
	useChannelStore(t, store)

	c, w := newTestContext("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gpt","stream":true,"messages":[]}`))
	c.Set("channel_id", "ch_1")
	c.Set("trace_id", "trace-stream")
	ChatCompletions(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if !strings.HasPrefix(w.Body.String(), payload) {
		t.Fatalf("stream body = %q, want prefix %q", w.Body.String(), payload)
	}
	if w.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content-type not forwarded: %v", w.Header())
	}
}

func TestChatCompletionsEmptyStreamReturns502(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	store := newTestStore(t)
	store.AddChannel(channel.Channel{
		ChannelID: "ch_1", BaseURL: srv.URL, Enabled: true,
		Health: channel.HealthStatus{Healthy: true},
	})
	useChannelStore(t, store)

	c, w := newTestContext("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gpt","stream":true,"messages":[]}`))
	c.Set("channel_id", "ch_1")
	c.Set("trace_id", "trace-empty")
	ChatCompletions(c)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", w.Code)
	}
	if !strings.Contains(w.Body.String(), "upstream stream ended before first content") {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "trace-empty") {
		t.Fatalf("trace id missing from error body: %s", w.Body.String())
	}
	// A successful 200 resets consecutive failures; a later probe failure counts up to 1 again.
	ch, _ := store.GetChannel("ch_1")
	if ch.Health.Healthy || ch.Health.ConsecFail != 1 || ch.Health.StatusCode != http.StatusBadGateway {
		t.Fatalf("probe failure not recorded: %+v", ch.Health)
	}
}

func TestListModelsWithoutStore(t *testing.T) {
	useChannelStore(t, nil)
	c, w := newTestContext("GET", "/v1/models", nil)
	ListModels(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	out := decodeJSON(t, w.Body.Bytes())
	if out["object"] != "list" {
		t.Fatalf("unexpected payload: %+v", out)
	}
	data, _ := out["data"].([]interface{})
	if len(data) != 0 {
		t.Fatalf("expected empty model list, got %+v", data)
	}
}

func TestListModelsForChannelWithMetadata(t *testing.T) {
	dir := t.TempDir()
	writeRelayCatalog(t, dir)
	t.Chdir(dir)

	store := newTestStore(t)
	if err := store.LoadModelCatalog(); err != nil {
		t.Fatalf("LoadModelCatalog failed: %v", err)
	}
	store.AddChannel(channel.Channel{
		ChannelID: "ch_1", ProviderType: "openai", Enabled: true,
		Models: []string{"m1"}, Health: channel.HealthStatus{Healthy: true},
	})
	useChannelStore(t, store)

	c, w := newTestContext("GET", "/v1/models", nil)
	c.Set("channel_id", "ch_1")
	ListModels(c)

	out := decodeJSON(t, w.Body.Bytes())
	data, _ := out["data"].([]interface{})
	if len(data) != 1 {
		t.Fatalf("expected one model, got %+v", data)
	}
	entry, _ := data[0].(map[string]interface{})
	if entry["id"] != "m1" || entry["owned_by"] != "openai" {
		t.Fatalf("unexpected model entry: %+v", entry)
	}
	if entry["display_name"] != "Model One" {
		t.Fatalf("model metadata not merged: %+v", entry)
	}
}

func TestListModelsAllEnabledDeduplicates(t *testing.T) {
	dir := t.TempDir()
	writeRelayCatalog(t, dir)
	t.Chdir(dir)

	store := newTestStore(t)
	if err := store.LoadModelCatalog(); err != nil {
		t.Fatalf("LoadModelCatalog failed: %v", err)
	}
	store.AddChannel(channel.Channel{ChannelID: "ch_a", ProviderType: "openai", Enabled: true, Models: []string{"m1", "m2"}, Health: channel.HealthStatus{Healthy: true}})
	store.AddChannel(channel.Channel{ChannelID: "ch_b", ProviderType: "azure", Enabled: true, Models: []string{"m1"}, Health: channel.HealthStatus{Healthy: true}})
	store.AddChannel(channel.Channel{ChannelID: "ch_off", ProviderType: "azure", Enabled: false, Models: []string{"m3"}, Health: channel.HealthStatus{Healthy: true}})
	useChannelStore(t, store)

	c, w := newTestContext("GET", "/v1/models", nil)
	c.Set("channel_id", "")
	ListModels(c)

	out := decodeJSON(t, w.Body.Bytes())
	data, _ := out["data"].([]interface{})
	if len(data) != 2 {
		t.Fatalf("expected deduplicated 2 models, got %+v", data)
	}
	ids := map[string]bool{}
	for _, item := range data {
		entry, _ := item.(map[string]interface{})
		ids[entry["id"].(string)] = true
	}
	if !ids["m1"] || !ids["m2"] || ids["m3"] {
		t.Fatalf("unexpected model set: %+v", ids)
	}

	// Falls back to the full available channel list when the requested channel is unavailable (disabled).
	c2, w2 := newTestContext("GET", "/v1/models", nil)
	c2.Set("channel_id", "ch_off")
	ListModels(c2)
	out2 := decodeJSON(t, w2.Body.Bytes())
	data2, _ := out2["data"].([]interface{})
	if len(data2) != 2 {
		t.Fatalf("disabled channel should fall back to all models, got %+v", data2)
	}
}

const relayCatalogYAML = `version: 1
models:
  - name: m1
    display_name: Model One
    provider: openai
    category: chat
`

func writeRelayCatalog(t *testing.T, dir string) {
	t.Helper()
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		t.Fatalf("create data dir failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "model-catalog.yaml"), []byte(relayCatalogYAML), 0644); err != nil {
		t.Fatalf("write catalog failed: %v", err)
	}
}

func TestRelayJSONEndpoints(t *testing.T) {
	cases := []struct {
		name   string
		handle gin.HandlerFunc
		path   string
	}{
		{"embeddings", Embeddings, "/v1/embeddings"},
		{"rerank", Rerank, "/v1/rerank"},
		{"image", CreateImage, "/v1/images/generations"},
		{"speech", CreateSpeech, "/v1/audio/speech"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"ok":true}`))
			}))
			defer srv.Close()

			store := newTestStore(t)
			store.AddChannel(channel.Channel{ChannelID: "ch_1", BaseURL: srv.URL, APIKey: "sk-up", Enabled: true, Health: channel.HealthStatus{Healthy: true}})
			useChannelStore(t, store)

			c, w := newTestContext("POST", tc.path, strings.NewReader(`{"model":"gpt"}`))
			c.Set("channel_id", "ch_1")
			tc.handle(c)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (%s)", w.Code, w.Body.String())
			}
			if gotPath != tc.path {
				t.Fatalf("upstream path = %q, want %q", gotPath, tc.path)
			}
		})
	}
}

func TestRelayJSONRejectsOversizedBody(t *testing.T) {
	old := maxJSONBodyBytes
	maxJSONBodyBytes = 8
	t.Cleanup(func() { maxJSONBodyBytes = old })

	useChannelStore(t, nil)
	c, w := newTestContext("POST", "/v1/embeddings", strings.NewReader(`{"model":"gpt"}`))
	Embeddings(c)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", w.Code)
	}
}

func TestRelayJSONWithoutUpstream(t *testing.T) {
	store := newTestStore(t)
	useChannelStore(t, store)

	c, w := newTestContext("POST", "/v1/embeddings", strings.NewReader(`{"model":"unknown"}`))
	Embeddings(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if !strings.Contains(w.Body.String(), "unsupported_endpoint") {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestRelayJSONRewritesMappedModel(t *testing.T) {
	var upstreamModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &payload)
		upstreamModel = payload.Model
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	store := newTestStore(t)
	store.AddChannel(channel.Channel{ChannelID: "ch_r", BaseURL: srv.URL, Enabled: true, Models: []string{"real-r"}, Health: channel.HealthStatus{Healthy: true}})
	store.AddMapping(channel.ModelMapping{LogicalModel: "alias-r", ChannelID: "ch_r", UpstreamModel: "real-r"})
	useChannelStore(t, store)

	c, _ := newTestContext("POST", "/v1/rerank", strings.NewReader(`{"model":"alias-r"}`))
	Rerank(c)

	if upstreamModel != "real-r" {
		t.Fatalf("upstream model = %q, want real-r", upstreamModel)
	}
	if got := c.GetString("channel_id"); got != "ch_r" {
		t.Fatalf("resolved channel_id = %q", got)
	}
}

func TestRelayJSONUpstreamUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := srv.URL
	srv.Close()

	store := newTestStore(t)
	store.AddChannel(channel.Channel{ChannelID: "ch_1", BaseURL: deadURL, Enabled: true, Health: channel.HealthStatus{Healthy: true}})
	useChannelStore(t, store)

	c, w := newTestContext("POST", "/v1/embeddings", strings.NewReader(`{"model":"gpt"}`))
	c.Set("channel_id", "ch_1")
	Embeddings(c)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", w.Code)
	}
	ch, _ := store.GetChannel("ch_1")
	if ch.Health.Healthy || ch.Health.ConsecFail != 1 || ch.Health.Error == "" {
		t.Fatalf("health not updated after transport error: %+v", ch.Health)
	}
}

func TestRelayJSONHealthByStatusCode(t *testing.T) {
	t.Run("5xx marks unhealthy", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer srv.Close()

		store := newTestStore(t)
		store.AddChannel(channel.Channel{ChannelID: "ch_1", BaseURL: srv.URL, Enabled: true, Health: channel.HealthStatus{Healthy: true}})
		useChannelStore(t, store)

		c, _ := newTestContext("POST", "/v1/embeddings", strings.NewReader(`{"model":"gpt"}`))
		c.Set("channel_id", "ch_1")
		Embeddings(c)

		ch, _ := store.GetChannel("ch_1")
		if ch.Health.Healthy || ch.Health.ConsecFail != 1 || ch.Health.StatusCode != http.StatusBadGateway {
			t.Fatalf("5xx health not recorded: %+v", ch.Health)
		}
	})

	t.Run("4xx keeps health", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer srv.Close()

		store := newTestStore(t)
		store.AddChannel(channel.Channel{ChannelID: "ch_1", BaseURL: srv.URL, Enabled: true, Health: channel.HealthStatus{Healthy: true}})
		useChannelStore(t, store)

		c, _ := newTestContext("POST", "/v1/embeddings", strings.NewReader(`{"model":"gpt"}`))
		c.Set("channel_id", "ch_1")
		Embeddings(c)

		ch, _ := store.GetChannel("ch_1")
		if !ch.Health.Healthy || ch.Health.ConsecFail != 0 {
			t.Fatalf("4xx must not change health: %+v", ch.Health)
		}
	})
}

func buildMultipartBody(t *testing.T, fields map[string]string, filename string, content string) (io.Reader, string) {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := writer.WriteField(k, v); err != nil {
			t.Fatalf("write field %q failed: %v", k, err)
		}
	}
	if filename != "" {
		part, err := writer.CreateFormFile("file", filename)
		if err != nil {
			t.Fatalf("create form file failed: %v", err)
		}
		if _, err := part.Write([]byte(content)); err != nil {
			t.Fatalf("write form file failed: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer failed: %v", err)
	}
	return &buf, writer.FormDataContentType()
}

func TestCreateTranscriptionRejectsInvalidForm(t *testing.T) {
	useChannelStore(t, nil)
	c, w := newTestContext("POST", "/v1/audio/transcriptions", strings.NewReader("not a multipart body"))
	c.Request.Header.Set("Content-Type", "application/json")
	CreateTranscription(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if !strings.Contains(w.Body.String(), "invalid multipart form") {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestCreateTranscriptionWithoutUpstream(t *testing.T) {
	store := newTestStore(t)
	useChannelStore(t, store)

	body, contentType := buildMultipartBody(t, map[string]string{"model": "unknown"}, "a.mp3", "data")
	c, w := newTestContext("POST", "/v1/audio/transcriptions", body)
	c.Request.Header.Set("Content-Type", contentType)
	CreateTranscription(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestCreateTranscriptionSuccess(t *testing.T) {
	var gotModel, gotFile string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotModel = r.FormValue("model")
		file, _, err := r.FormFile("file")
		if err == nil {
			data, _ := io.ReadAll(file)
			gotFile = string(data)
			_ = file.Close()
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"text":"ok"}`))
	}))
	defer srv.Close()

	store := newTestStore(t)
	store.AddChannel(channel.Channel{ChannelID: "ch_stt", BaseURL: srv.URL, APIKey: "sk-stt", Enabled: true, Health: channel.HealthStatus{Healthy: true}})
	useChannelStore(t, store)

	body, contentType := buildMultipartBody(t, map[string]string{"model": "whisper-1"}, "a.mp3", "audio-bytes")
	c, w := newTestContext("POST", "/v1/audio/transcriptions", body)
	c.Request.Header.Set("Content-Type", contentType)
	c.Set("channel_id", "ch_stt")
	CreateTranscription(c)

	if w.Code != http.StatusOK || w.Body.String() != `{"text":"ok"}` {
		t.Fatalf("unexpected response: %d %q", w.Code, w.Body.String())
	}
	if gotModel != "whisper-1" || gotFile != "audio-bytes" {
		t.Fatalf("upstream form mismatch: model=%q file=%q", gotModel, gotFile)
	}
}

func TestCreateTranscriptionRewritesMappedModel(t *testing.T) {
	var gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotModel = r.FormValue("model")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	store := newTestStore(t)
	store.AddChannel(channel.Channel{ChannelID: "ch_stt", BaseURL: srv.URL, Enabled: true, Models: []string{"whisper-real"}, Health: channel.HealthStatus{Healthy: true}})
	store.AddMapping(channel.ModelMapping{LogicalModel: "alias-audio", ChannelID: "ch_stt", UpstreamModel: "whisper-real"})
	useChannelStore(t, store)

	body, contentType := buildMultipartBody(t, map[string]string{"model": "alias-audio"}, "a.mp3", "data")
	c, w := newTestContext("POST", "/v1/audio/transcriptions", body)
	c.Request.Header.Set("Content-Type", contentType)
	CreateTranscription(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if gotModel != "whisper-real" {
		t.Fatalf("upstream model = %q, want whisper-real", gotModel)
	}
}

func TestCreateTranscriptionUpstreamUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := srv.URL
	srv.Close()

	store := newTestStore(t)
	store.AddChannel(channel.Channel{ChannelID: "ch_stt", BaseURL: deadURL, Enabled: true, Health: channel.HealthStatus{Healthy: true}})
	useChannelStore(t, store)

	body, contentType := buildMultipartBody(t, map[string]string{"model": "whisper-1"}, "", "")
	c, w := newTestContext("POST", "/v1/audio/transcriptions", body)
	c.Request.Header.Set("Content-Type", contentType)
	c.Set("channel_id", "ch_stt")
	CreateTranscription(c)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", w.Code)
	}
	ch, _ := store.GetChannel("ch_stt")
	if ch.Health.Healthy || ch.Health.ConsecFail != 1 {
		t.Fatalf("health not updated: %+v", ch.Health)
	}
}

func TestUpdateChannelHealthHelpers(t *testing.T) {
	// No-op when the store is not set.
	useChannelStore(t, nil)
	updateChannelHealth("x", false, 500, "err")
	updateChannelHealthAfterRequest("x", false, 500)

	store := newTestStore(t)
	store.AddChannel(channel.Channel{ChannelID: "ch_1", Enabled: true, Health: channel.HealthStatus{Healthy: true, ConsecFail: 2}})
	useChannelStore(t, store)

	// An existing channel's consecutive failures increase by 1.
	updateChannelHealth("ch_1", false, 500, "boom")
	ch, _ := store.GetChannel("ch_1")
	if ch.Health.Healthy || ch.Health.ConsecFail != 3 || ch.Health.Error != "boom" {
		t.Fatalf("unexpected health: %+v", ch.Health)
	}

	// Reset on success.
	updateChannelHealth("ch_1", true, 200, "")
	ch, _ = store.GetChannel("ch_1")
	if !ch.Health.Healthy || ch.Health.ConsecFail != 0 {
		t.Fatalf("success did not reset health: %+v", ch.Health)
	}

	// Non-existent channel: ConsecFail starts at 1 (the channel is not created).
	updateChannelHealth("missing", false, 500, "err")
	if _, ok := store.GetChannel("missing"); ok {
		t.Fatal("updateChannelHealth must not create channels")
	}

	// 4xx is skipped.
	updateChannelHealthAfterRequest("ch_1", false, http.StatusTooManyRequests)
	ch, _ = store.GetChannel("ch_1")
	if !ch.Health.Healthy {
		t.Fatalf("4xx must not change health: %+v", ch.Health)
	}

	// 5xx increments the failure counter.
	updateChannelHealthAfterRequest("ch_1", false, http.StatusInternalServerError)
	ch, _ = store.GetChannel("ch_1")
	if ch.Health.Healthy || ch.Health.ConsecFail != 1 || ch.Health.StatusCode != http.StatusInternalServerError {
		t.Fatalf("5xx health not recorded: %+v", ch.Health)
	}
	updateChannelHealthAfterRequest("missing", false, http.StatusInternalServerError)
}

func TestResolveUpstream(t *testing.T) {
	useChannelStore(t, nil)
	if url, key, model, chID := resolveUpstream("ch_1", "gpt", "/v1/x"); url != "" || key != "" || model != "" || chID != "" {
		t.Fatalf("expected empty resolution without store: %q %q %q %q", url, key, model, chID)
	}

	store := newTestStore(t)
	store.AddChannel(channel.Channel{ChannelID: "ch_1", BaseURL: "https://api.example.com/", APIKey: "sk-1", Enabled: true, Health: channel.HealthStatus{Healthy: true}})
	store.AddChannel(channel.Channel{ChannelID: "ch_map", BaseURL: "https://map.example.com", APIKey: "sk-map", Enabled: true, Models: []string{"real"}, Health: channel.HealthStatus{Healthy: true}})
	store.AddMapping(channel.ModelMapping{LogicalModel: "alias", ChannelID: "ch_map", UpstreamModel: "real"})
	useChannelStore(t, store)

	url, key, model, chID := resolveUpstream("ch_1", "gpt", "/v1/x")
	if url != "https://api.example.com/v1/x" || key != "sk-1" || model != "gpt" || chID != "ch_1" {
		t.Fatalf("direct resolution failed: %q %q %q %q", url, key, model, chID)
	}

	url, key, model, chID = resolveUpstream("", "alias", "/v1/x")
	if url != "https://map.example.com/v1/x" || key != "sk-map" || model != "real" || chID != "ch_map" {
		t.Fatalf("mapped resolution failed: %q %q %q %q", url, key, model, chID)
	}

	if url, _, _, _ := resolveUpstream("", "unknown", "/v1/x"); url != "" {
		t.Fatalf("expected empty resolution for unknown model, got %q", url)
	}
}

func TestReadJSONBodyReadError(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", errReader{})

	if _, ok := readJSONBody(c); ok {
		t.Fatal("expected read error to be reported")
	}
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestCopyStreamHandlesWriteError(t *testing.T) {
	c, _ := gin.CreateTestContext(&failingWriter{})
	c.Request = httptest.NewRequest("GET", "/", nil)
	// A failing write should return immediately instead of panicking.
	copyStream(c, strings.NewReader("payload"))
}

func TestCopyStreamHandlesReadError(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/", nil)
	copyStream(c, errReader{})
}

func TestShortHashAndRecordTrace(t *testing.T) {
	if got := shortHash(""); got != "" {
		t.Fatalf("shortHash(\"\") = %q, want empty", got)
	}
	if got := shortHash("tenant-1"); got == "" {
		t.Fatal("shortHash returned empty for non-empty input")
	}

	// Returns safely when the trace store is not initialized.
	recordTrace("trace-1", "tenant", "user", "device", "ch", "m", "POST", "/p", 200, 5, "127.0.0.1", "chat")

	trace.InitStore(filepath.Join(t.TempDir(), "trace.db"))
	if trace.GetStore() == nil {
		t.Fatal("trace store should be initialized")
	}
	defer trace.GetStore().Close()
	// The write path should also run safely once initialized.
	recordTrace("trace-2", "", "", "", "", "m", "POST", "/p", 500, 7, "", "chat")
}
