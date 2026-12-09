package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/auth"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/channel"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/trace"
)

// TestRelayAttackMatrix covers privilege escalation, parameter tampering, and replay on the community relay data plane:
//
//	a) calling /relay/chat/completions without/with forged credentials → 401;
//	b) forging X-Upstream-Model does not change the actual upstream model;
//	c) sending two consecutive requests with the same X-Request-Id: the community relay does not
//	   suppress metering by client request_id, the server creates an independent trace record per request, and both requests hit the upstream.
func TestRelayAttackMatrix(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("JWT_SECRET", "relay-attack-matrix-jwt-secret-0123456789")
	t.Setenv("RATE_LIMIT_RPM", "600")

	upstreamModels := make(chan string, 8)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(raw, &payload)
		upstreamModels <- payload.Model

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-test","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
	}))
	defer upstream.Close()

	router, err := BuildRouter()
	if err != nil {
		t.Fatalf("BuildRouter failed: %v", err)
	}
	store := routerStore
	t.Cleanup(func() {
		if store != nil {
			_ = store.Close()
		}
	})

	store.AddChannel(channel.Channel{
		ChannelID:    "chan-test",
		ProviderType: "openai",
		DisplayName:  "Test Upstream",
		BaseURL:      upstream.URL,
		APIKey:       "sk-test",
		Enabled:      true,
		Models:       []string{"gpt-4o-mini"},
		Weight:       100,
		Health:       channel.HealthStatus{Healthy: true},
	})

	trace.InitStore(store.DBPath())
	// The trace store holds its own handle on the same SQLite file as
	// the channel store; without closing it, the TempDir cleanup cannot
	// remove relay-gateway.db on Windows.
	t.Cleanup(func() {
		if ts := trace.GetStore(); ts != nil {
			ts.Close()
		}
	})

	token, err := auth.GenerateToken("user-attack", "chan-test")
	if err != nil {
		t.Fatalf("generate token failed: %v", err)
	}

	post := func(authHeader string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/relay/chat/completions",
			strings.NewReader(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Content-Type", "application/json")
		if authHeader != "" {
			req.Header.Set("Authorization", authHeader)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	t.Run("missing_or_forged_credentials_are_rejected", func(t *testing.T) {
		anonymous := post("", nil)
		if anonymous.Code != http.StatusUnauthorized && anonymous.Code != http.StatusForbidden {
			t.Fatalf("anonymous relay request returned %d, want 401/403: %s", anonymous.Code, anonymous.Body.String())
		}

		forged := post("Bearer forged-token", nil)
		if forged.Code != http.StatusUnauthorized && forged.Code != http.StatusForbidden {
			t.Fatalf("forged relay credential returned %d, want 401/403: %s", forged.Code, forged.Body.String())
		}
	})

	t.Run("upstream_model_header_is_ignored", func(t *testing.T) {
		rec := post("Bearer "+token, map[string]string{"X-Upstream-Model": "claude-3-opus"})
		if rec.Code != http.StatusOK {
			t.Fatalf("relay request failed: %d %s", rec.Code, rec.Body.String())
		}
		select {
		case model := <-upstreamModels:
			if model != "gpt-4o-mini" {
				t.Fatalf("upstream model was rewritten by client header: %q", model)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for upstream request")
		}
	})

	t.Run("replayed_request_id_does_not_suppress_records", func(t *testing.T) {
		headers := map[string]string{"X-Request-Id": "client-fixed-request-id"}
		first := post("Bearer "+token, headers)
		if first.Code != http.StatusOK {
			t.Fatalf("first relay request failed: %d %s", first.Code, first.Body.String())
		}
		second := post("Bearer "+token, headers)
		if second.Code != http.StatusOK {
			t.Fatalf("second relay request failed: %d %s", second.Code, second.Body.String())
		}

		// Both requests must reach the upstream, showing the client request_id is not used for dedup/suppression.
		for i := 0; i < 2; i++ {
			select {
			case model := <-upstreamModels:
				if model != "gpt-4o-mini" {
					t.Fatalf("unexpected upstream model: %q", model)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for upstream request")
			}
		}

		// Trace records are written asynchronously by the server; wait for two independent records to appear.
		var records []trace.Record
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			records, err = trace.GetStore().QueryByUserID("user-attack", 10)
			if err == nil && len(records) >= 2 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if len(records) < 2 {
			t.Fatalf("expected two independent trace records, got %d", len(records))
		}
		seen := make(map[string]bool)
		for _, rec := range records {
			if rec.TraceID == "client-fixed-request-id" {
				t.Fatalf("client X-Request-Id leaked into server trace key: %q", rec.TraceID)
			}
			seen[rec.TraceID] = true
		}
		if len(seen) < 2 {
			t.Fatalf("replayed client request id suppressed server records: %v", seen)
		}
	})
}
