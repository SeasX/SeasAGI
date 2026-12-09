package ops

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/channel"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/trace"
	"github.com/SeasAGI/SeasAGI-Server/shared/timeutil"
)

func newOpsRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/ops/overview", GetOverview)
	r.GET("/ops/channels/health", ListChannelHealth)
	r.GET("/ops/traces/:trace_id", GetTraceByID)
	r.GET("/ops/traces", QueryTraces)
	r.POST("/ops/channels/:channel_id/drain", DrainChannel)
	r.POST("/ops/channels/:channel_id/restore", RestoreChannel)
	r.POST("/ops/channels/:channel_id/read-only", SetChannelReadOnly)
	r.POST("/ops/channels/:channel_id/weight", SetChannelWeight)
	r.POST("/ops/channels/:channel_id/gray", SetChannelGray)
	r.PUT("/ops/channels/:channel_id/credential", SetChannelCredential)
	r.GET("/ops/alerts", GetAlertPanel)
	return r
}

func do(r http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func expectStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, want, w.Body.String())
	}
}

// The full flow is verified in order: first cover the fail-closed branch while the store is uninitialized, then initialize a real (temp dir) store to cover the success branch.
func TestOpsHandlers(t *testing.T) {
	r := newOpsRouter()

	t.Run("channel store not initialized", func(t *testing.T) {
		if channel.GetGlobalStore() != nil {
			t.Skip("global channel store already initialized by another test")
		}
		cases := []struct{ method, path, body string }{
			{http.MethodGet, "/ops/overview", ""},
			{http.MethodGet, "/ops/channels/health", ""},
			{http.MethodPost, "/ops/channels/a/drain", ""},
			{http.MethodPost, "/ops/channels/a/restore", ""},
			{http.MethodPost, "/ops/channels/a/read-only", `{"read_only":true}`},
			{http.MethodPost, "/ops/channels/a/weight", `{"weight":10}`},
			{http.MethodPost, "/ops/channels/a/gray", `{"gray_percent":5}`},
			{http.MethodGet, "/ops/alerts", ""},
		}
		for _, tc := range cases {
			expectStatus(t, do(r, tc.method, tc.path, tc.body), http.StatusServiceUnavailable)
		}
	})

	t.Run("trace store not initialized", func(t *testing.T) {
		if trace.GetStore() != nil {
			t.Skip("global trace store already initialized by another test")
		}
		expectStatus(t, do(r, http.MethodGet, "/ops/traces/t-1", ""), http.StatusServiceUnavailable)
		expectStatus(t, do(r, http.MethodGet, "/ops/traces", ""), http.StatusServiceUnavailable)
	})

	// --- Initialize the channel store (HOME points at a temp dir so real data is not written) ---
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	store, err := channel.NewStore()
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	store.AddChannel(channel.Channel{
		ChannelID: "a", ProviderType: "openai", DisplayName: "alpha", BaseURL: "https://a.invalid",
		Enabled: true, Health: channel.HealthStatus{Healthy: true, StatusCode: 200}, Weight: 100,
	})
	store.AddChannel(channel.Channel{
		ChannelID: "b", ProviderType: "anthropic", DisplayName: "bravo", BaseURL: "https://b.invalid",
		Enabled: true, ReadOnly: true, GrayPercent: 10, Weight: 50,
		Health: channel.HealthStatus{Healthy: false, ConsecFail: 3, Error: "boom"},
	})
	store.AddChannel(channel.Channel{
		ChannelID: "c", ProviderType: "gemini", DisplayName: "charlie", BaseURL: "https://c.invalid",
		Enabled: false, Health: channel.HealthStatus{Healthy: false},
	})

	t.Run("overview counts", func(t *testing.T) {
		w := do(r, http.MethodGet, "/ops/overview", "")
		expectStatus(t, w, http.StatusOK)
		var body struct {
			Channels struct {
				Total     int `json:"total"`
				Healthy   int `json:"healthy"`
				Unhealthy int `json:"unhealthy"`
			} `json:"channels"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if body.Channels.Total != 3 || body.Channels.Healthy != 1 || body.Channels.Unhealthy != 2 {
			t.Fatalf("unexpected overview: %+v", body.Channels)
		}
	})

	t.Run("list channel health", func(t *testing.T) {
		w := do(r, http.MethodGet, "/ops/channels/health", "")
		expectStatus(t, w, http.StatusOK)
		var body struct {
			Object string `json:"object"`
			Data   []struct {
				ChannelID   string `json:"channel_id"`
				DisplayName string `json:"display_name"`
				Enabled     bool   `json:"enabled"`
				Healthy     bool   `json:"healthy"`
				StatusCode  int    `json:"status_code"`
				ConsecFail  int    `json:"consec_fail"`
				Error       string `json:"error"`
				ReadOnly    bool   `json:"read_only"`
				Weight      int    `json:"weight"`
				GrayPercent int    `json:"gray_percent"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if body.Object != "list" || len(body.Data) != 3 {
			t.Fatalf("unexpected list response: %+v", body)
		}
	})

	t.Run("drain and restore", func(t *testing.T) {
		expectStatus(t, do(r, http.MethodPost, "/ops/channels/a/drain", ""), http.StatusOK)
		if ch, _ := store.GetChannel("a"); ch.Enabled {
			t.Fatal("drain should disable channel")
		}
		expectStatus(t, do(r, http.MethodPost, "/ops/channels/a/restore", ""), http.StatusOK)
		if ch, _ := store.GetChannel("a"); !ch.Enabled {
			t.Fatal("restore should enable channel")
		}
		expectStatus(t, do(r, http.MethodPost, "/ops/channels/missing/drain", ""), http.StatusNotFound)
		expectStatus(t, do(r, http.MethodPost, "/ops/channels/missing/restore", ""), http.StatusNotFound)
	})

	t.Run("set read only", func(t *testing.T) {
		expectStatus(t, do(r, http.MethodPost, "/ops/channels/a/read-only", `{"read_only":true}`), http.StatusOK)
		if ch, _ := store.GetChannel("a"); !ch.ReadOnly {
			t.Fatal("read_only not updated")
		}
		expectStatus(t, do(r, http.MethodPost, "/ops/channels/missing/read-only", `{"read_only":true}`), http.StatusNotFound)
		expectStatus(t, do(r, http.MethodPost, "/ops/channels/a/read-only", "not-json"), http.StatusBadRequest)
	})

	t.Run("set weight", func(t *testing.T) {
		expectStatus(t, do(r, http.MethodPost, "/ops/channels/a/weight", `{"weight":42}`), http.StatusOK)
		if ch, _ := store.GetChannel("a"); ch.Weight != 42 {
			t.Fatalf("weight = %d, want 42", ch.Weight)
		}
		expectStatus(t, do(r, http.MethodPost, "/ops/channels/missing/weight", `{"weight":42}`), http.StatusNotFound)
		expectStatus(t, do(r, http.MethodPost, "/ops/channels/a/weight", "not-json"), http.StatusBadRequest)
	})

	t.Run("set gray percent", func(t *testing.T) {
		expectStatus(t, do(r, http.MethodPost, "/ops/channels/a/gray", `{"gray_percent":7}`), http.StatusOK)
		if ch, _ := store.GetChannel("a"); ch.GrayPercent != 7 {
			t.Fatalf("gray_percent = %d, want 7", ch.GrayPercent)
		}
		expectStatus(t, do(r, http.MethodPost, "/ops/channels/missing/gray", `{"gray_percent":7}`), http.StatusNotFound)
		expectStatus(t, do(r, http.MethodPost, "/ops/channels/a/gray", "not-json"), http.StatusBadRequest)
	})

	t.Run("set upstream credential", func(t *testing.T) {
		expectStatus(t, do(r, http.MethodPut, "/ops/channels/b/credential", `{"api_key":"sk-upstream-b"}`), http.StatusOK)
		if ch, _ := store.GetChannel("b"); ch.APIKey != "sk-upstream-b" {
			t.Fatalf("api_key not stored, got %q", ch.APIKey)
		}
		// The credential must never be echoed back to callers.
		if strings.Contains(do(r, http.MethodPut, "/ops/channels/b/credential", `{"api_key":"sk-upstream-b"}`).Body.String(), "sk-upstream-b") {
			t.Fatal("response leaked the upstream credential")
		}
		expectStatus(t, do(r, http.MethodPut, "/ops/channels/missing/credential", `{"api_key":"x"}`), http.StatusNotFound)
		expectStatus(t, do(r, http.MethodPut, "/ops/channels/a/credential", `{"api_key":""}`), http.StatusBadRequest)
	})

	t.Run("alert panel", func(t *testing.T) {
		w := do(r, http.MethodGet, "/ops/alerts", "")
		expectStatus(t, w, http.StatusOK)
		var body struct {
			AlertCount int `json:"alert_count"`
			Alerts     []struct {
				ChannelID string `json:"channel_id"`
				Severity  string `json:"severity"`
				Type      string `json:"type"`
			} `json:"alerts"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		// Channel a was made read-only in the case above; channel b is enabled + unhealthy + read-only, producing one warning each;
		// channel c is disabled and should be skipped.
		if body.AlertCount != 3 || len(body.Alerts) != 3 {
			t.Fatalf("unexpected alerts: %+v", body)
		}
		for _, alert := range body.Alerts {
			if alert.ChannelID == "c" {
				t.Fatalf("disabled channel should not raise alerts: %+v", alert)
			}
		}
	})

	// --- Initialize the trace store and verify the query endpoints ---
	trace.InitStore(filepath.Join(t.TempDir(), "trace.db"))
	ts := trace.GetStore()
	if ts == nil {
		t.Fatal("trace store should be initialized")
	}
	defer ts.Close()

	now := timeutil.NowSQLite()
	ts.Insert(trace.Record{TraceID: "t-1", UserID: "u-1", DeviceID: "d-1", TenantID: "default", CreatedAt: now})
	ts.Insert(trace.Record{TraceID: "t-2", UserID: "u-2", DeviceID: "d-2", TenantID: "default", CreatedAt: now})

	t.Run("get trace by id", func(t *testing.T) {
		w := do(r, http.MethodGet, "/ops/traces/t-1", "")
		expectStatus(t, w, http.StatusOK)
		var rec trace.Record
		if err := json.Unmarshal(w.Body.Bytes(), &rec); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if rec.TraceID != "t-1" || rec.UserID != "u-1" {
			t.Fatalf("unexpected record: %+v", rec)
		}
		expectStatus(t, do(r, http.MethodGet, "/ops/traces/missing", ""), http.StatusNotFound)
	})

	t.Run("query traces by user", func(t *testing.T) {
		w := do(r, http.MethodGet, "/ops/traces?user_id=u-1", "")
		expectStatus(t, w, http.StatusOK)
		assertRecords(t, w, 1)
	})

	t.Run("query traces by device", func(t *testing.T) {
		w := do(r, http.MethodGet, "/ops/traces?device_id=d-2", "")
		expectStatus(t, w, http.StatusOK)
		assertRecords(t, w, 1)
	})

	t.Run("query recent with limit normalization", func(t *testing.T) {
		for _, path := range []string{"/ops/traces", "/ops/traces?limit=0", "/ops/traces?limit=-1", "/ops/traces?limit=abc", "/ops/traces?limit=500"} {
			w := do(r, http.MethodGet, path, "")
			expectStatus(t, w, http.StatusOK)
			assertRecords(t, w, 2)
		}
	})
}

func assertRecords(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	var body struct {
		Object string         `json:"object"`
		Data   []trace.Record `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Object != "list" || len(body.Data) != want {
		t.Fatalf("unexpected records response: %+v (want %d)", body, want)
	}
}
