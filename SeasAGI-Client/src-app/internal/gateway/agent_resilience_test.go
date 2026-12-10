package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

const resilienceCombo = "resilience-combo"

// scriptedUpstream is an OpenAI-compatible upstream whose behavior is scripted per hit (1-based).
type scriptedUpstream struct {
	srv      *httptest.Server
	hits     atomic.Int32
	inFlight atomic.Int32
	maxSeen  atomic.Int32
}

func newScriptedUpstream(t *testing.T, script func(w http.ResponseWriter, r *http.Request, hit int)) *scriptedUpstream {
	t.Helper()
	up := &scriptedUpstream{}
	up.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit := int(up.hits.Add(1))
		now := up.inFlight.Add(1)
		defer up.inFlight.Add(-1)
		for {
			prev := up.maxSeen.Load()
			if now <= prev || up.maxSeen.CompareAndSwap(prev, now) {
				break
			}
		}
		script(w, r, hit)
	}))
	t.Cleanup(up.srv.Close)
	return up
}

// replyOK writes a successful chat completion, streaming when the request asked for it.
func replyOK(w http.ResponseWriter, r *http.Request, text string) {
	var body struct {
		Stream bool `json:"stream"`
	}
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &body)
	if body.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: {\"id\":\"ok\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q}}]}\n\n", text)
		_, _ = io.WriteString(w, "data: {\"id\":\"ok\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"id":"ok","object":"chat.completion","model":"test-model","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`, text)
}

func replyStatus(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

type testChannel struct {
	id           string
	providerType string
	url          string
}

// newResilienceGateway builds a gateway whose combo tries the channels in order. resilience is the
// agent_resilience config block (nil leaves the mode off).
func newResilienceGateway(t *testing.T, channels []testChannel, resilience map[string]any) *Service {
	t.Helper()
	steps := make([]map[string]any, 0, len(channels))
	chans := make([]map[string]any, 0, len(channels))
	for _, ch := range channels {
		provider := ch.providerType
		if provider == "" {
			provider = "openai"
		}
		steps = append(steps, map[string]any{"channel_id": ch.id, "model": "test-model"})
		chans = append(chans, map[string]any{
			"channel_id":    ch.id,
			"channel_type":  "byok",
			"provider_type": provider,
			"display_name":  ch.id,
			"base_url":      ch.url,
			"enabled":       true,
			"health_status": "healthy",
			"weight":        1,
		})
	}
	cfg := map[string]any{
		"default_model":      resilienceCombo,
		"default_combo_name": resilienceCombo,
		"routing_strategy":   "fallback",
		"rtk_enabled":        false,
		"caveman_enabled":    false,
		"model_combos": []map[string]any{{
			"name":     resilienceCombo,
			"strategy": "fallback",
			"steps":    steps,
		}},
	}
	if resilience != nil {
		cfg["agent_resilience"] = resilience
	}
	data, err := json.Marshal(map[string]any{"config": cfg, "channels": chans})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return newIntegrationGateway(t, path)
}

func resilienceChatBody(stream bool) string {
	return fmt.Sprintf(`{"model":%q,"stream":%v,"messages":[{"role":"user","content":"ping"}]}`, resilienceCombo, stream)
}

func postChatCtx(ctx context.Context, svc *Service, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+integrationAccessToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	svc.handleChatCompletions(rec, req)
	return rec
}

// openCircuit replaces the channel's breaker with one that is open for reset.
func openCircuit(svc *Service, channelID string, reset time.Duration) *providers.CircuitBreaker {
	cb := providers.NewCircuitBreaker(1, reset)
	cb.RecordFailure()
	svc.cbMu.Lock()
	svc.circuitBreakers[channelID] = cb
	svc.cbMu.Unlock()
	return cb
}

func enabledResilience(extra map[string]any) map[string]any {
	cfg := map[string]any{"enabled": true, "max_wait_sec": 5, "retry_interval_ms": 50, "max_retry_interval_ms": 200}
	for k, v := range extra {
		cfg[k] = v
	}
	return cfg
}

// ---- 1. Network errors and 408 fail over (bug fix; resilience mode off) ----

func TestNetworkErrorFailsOverToNextChannel(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close() // connection refused

	backup := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { replyOK(w, r, "from-backup") })
	svc := newResilienceGateway(t, []testChannel{{id: "ch_dead", url: deadURL}, {id: "ch_backup", url: backup.srv.URL}}, nil)

	for _, stream := range []bool{false, true} {
		rec := postChat(t, svc, resilienceChatBody(stream))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from-backup") {
			t.Fatalf("stream=%v: network error must fail over, got %d: %s", stream, rec.Code, rec.Body.String())
		}
	}
}

func TestHTTP408FailsOverToNextChannel(t *testing.T) {
	timeout := newScriptedUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		replyStatus(w, http.StatusRequestTimeout, `{"error":{"message":"request timeout"}}`)
	})
	backup := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { replyOK(w, r, "from-backup") })
	svc := newResilienceGateway(t, []testChannel{{id: "ch_408", url: timeout.srv.URL}, {id: "ch_backup", url: backup.srv.URL}}, nil)

	rec := postChat(t, svc, resilienceChatBody(false))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from-backup") {
		t.Fatalf("408 must fail over, got %d: %s", rec.Code, rec.Body.String())
	}
	if timeout.hits.Load() != 1 || backup.hits.Load() != 1 {
		t.Fatalf("hits primary=%d backup=%d, want 1/1", timeout.hits.Load(), backup.hits.Load())
	}
}

// ---- 2. Stream startup placeholders + in-stream error events fail over before the first byte ----

func TestStreamErrorEventAfterPlaceholdersFailsOver(t *testing.T) {
	flaky := newScriptedUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"flaky-placeholder\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"error\":{\"message\":\"upstream overloaded\",\"type\":\"server_error\"}}\n\n")
	})
	backup := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { replyOK(w, r, "from-backup") })
	svc := newResilienceGateway(t, []testChannel{{id: "ch_flaky", url: flaky.srv.URL}, {id: "ch_backup", url: backup.srv.URL}}, nil)

	rec := postChat(t, svc, resilienceChatBody(true))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "from-backup") {
		t.Fatalf("in-stream error before output must fail over, got %d: %s", rec.Code, body)
	}
	if strings.Contains(body, "flaky-placeholder") || strings.Contains(body, "upstream overloaded") {
		t.Fatalf("buffered placeholders of the failed upstream leaked to the client: %s", body)
	}
}

func TestAnthropicStreamErrorEventFailsOver(t *testing.T) {
	anthropic := newScriptedUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"content\":[],\"usage\":{\"input_tokens\":3}}}\n\n")
		_, _ = io.WriteString(w, "event: ping\ndata: {\"type\":\"ping\"}\n\n")
		_, _ = io.WriteString(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n")
	})
	backup := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { replyOK(w, r, "from-backup") })
	svc := newResilienceGateway(t, []testChannel{
		{id: "ch_anthropic", providerType: "anthropic", url: anthropic.srv.URL},
		{id: "ch_backup", url: backup.srv.URL},
	}, nil)

	rec := postChat(t, svc, resilienceChatBody(true))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from-backup") {
		t.Fatalf("anthropic error event before output must fail over, got %d: %s", rec.Code, rec.Body.String())
	}
	if anthropic.hits.Load() != 1 {
		t.Fatalf("anthropic upstream hits = %d, want 1", anthropic.hits.Load())
	}
}

// Placeholders of the upstream that does produce output are replayed in order, unchanged.
func TestStreamPlaceholdersReplayedOnSuccess(t *testing.T) {
	up := newScriptedUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, ": keep-alive\n\n")
		_, _ = io.WriteString(w, "data: {\"id\":\"p1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"id\":\"p1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"real-output\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	})
	svc := newResilienceGateway(t, []testChannel{{id: "ch_only", url: up.srv.URL}}, nil)

	rec := postChat(t, svc, resilienceChatBody(true))
	body := rec.Body.String()
	role := strings.Index(body, `"role":"assistant"`)
	output := strings.Index(body, "real-output")
	if rec.Code != http.StatusOK || role < 0 || output < 0 || role > output {
		t.Fatalf("placeholder must be replayed before the output, got %d: %s", rec.Code, body)
	}
}

// ---- 3a. Resilience mode: channel-level vs request-level 4xx ----

func TestResilienceFailsOverChannelLevel401(t *testing.T) {
	unauthorized := func(w http.ResponseWriter, _ *http.Request, _ int) {
		replyStatus(w, http.StatusUnauthorized, `{"error":{"message":"invalid api key","type":"authentication_error"}}`)
	}

	t.Run("enabled", func(t *testing.T) {
		bad := newScriptedUpstream(t, unauthorized)
		backup := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { replyOK(w, r, "from-backup") })
		svc := newResilienceGateway(t, []testChannel{{id: "ch_401", url: bad.srv.URL}, {id: "ch_backup", url: backup.srv.URL}}, enabledResilience(nil))
		rec := postChat(t, svc, resilienceChatBody(false))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from-backup") {
			t.Fatalf("resilience mode must fail over a channel-level 401, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("disabled", func(t *testing.T) {
		bad := newScriptedUpstream(t, unauthorized)
		backup := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { replyOK(w, r, "from-backup") })
		svc := newResilienceGateway(t, []testChannel{{id: "ch_401", url: bad.srv.URL}, {id: "ch_backup", url: backup.srv.URL}}, nil)
		rec := postChat(t, svc, resilienceChatBody(false))
		if rec.Code != http.StatusUnauthorized || backup.hits.Load() != 0 {
			t.Fatalf("default mode keeps 401 fail-fast, got %d (backup hits %d)", rec.Code, backup.hits.Load())
		}
	})

	t.Run("single-channel", func(t *testing.T) {
		bad := newScriptedUpstream(t, unauthorized)
		svc := newResilienceGateway(t, []testChannel{{id: "ch_401", url: bad.srv.URL}}, enabledResilience(nil))
		start := time.Now()
		rec := postChat(t, svc, resilienceChatBody(false))
		if rec.Code != http.StatusUnauthorized || bad.hits.Load() != 1 {
			t.Fatalf("a single channel's 401 is surfaced without holding, got %d (hits %d)", rec.Code, bad.hits.Load())
		}
		if time.Since(start) > 2*time.Second {
			t.Fatal("auth failures are not transient and must not be held")
		}
	})
}

func TestResilienceNeverFailsOverRequestBodyErrors(t *testing.T) {
	bad := newScriptedUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		replyStatus(w, http.StatusBadRequest, `{"error":{"message":"messages: field required","type":"invalid_request_error"}}`)
	})
	backup := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { replyOK(w, r, "from-backup") })
	svc := newResilienceGateway(t, []testChannel{{id: "ch_400", url: bad.srv.URL}, {id: "ch_backup", url: backup.srv.URL}}, enabledResilience(nil))

	rec := postChat(t, svc, resilienceChatBody(false))
	if rec.Code != http.StatusBadRequest || backup.hits.Load() != 0 || bad.hits.Load() != 1 {
		t.Fatalf("request-body 400 must be surfaced as-is, got %d (primary %d, backup %d)", rec.Code, bad.hits.Load(), backup.hits.Load())
	}
}

// ---- 3b. Hold while every candidate is temporarily unavailable ----

func TestResilienceHoldsUntilCircuitRecovers(t *testing.T) {
	up := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { replyOK(w, r, "recovered") })

	t.Run("enabled", func(t *testing.T) {
		svc := newResilienceGateway(t, []testChannel{{id: "ch_only", url: up.srv.URL}}, enabledResilience(nil))
		openCircuit(svc, "ch_only", 300*time.Millisecond)
		start := time.Now()
		rec := postChat(t, svc, resilienceChatBody(true))
		elapsed := time.Since(start)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "recovered") {
			t.Fatalf("held request must succeed after the breaker recovers, got %d: %s", rec.Code, rec.Body.String())
		}
		if elapsed < 250*time.Millisecond {
			t.Fatalf("request returned after %v, before the breaker could recover", elapsed)
		}
	})

	t.Run("disabled", func(t *testing.T) {
		before := up.hits.Load()
		svc := newResilienceGateway(t, []testChannel{{id: "ch_only", url: up.srv.URL}}, nil)
		openCircuit(svc, "ch_only", time.Minute)
		rec := postChat(t, svc, resilienceChatBody(false))
		if rec.Code == http.StatusOK || up.hits.Load() != before {
			t.Fatalf("default mode fails fast on an open circuit, got %d", rec.Code)
		}
	})
}

func TestResilienceHoldRetriesTransientFailures(t *testing.T) {
	up := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, hit int) {
		if hit <= 2 {
			replyStatus(w, http.StatusServiceUnavailable, `{"error":{"message":"overloaded"}}`)
			return
		}
		replyOK(w, r, "third-time-lucky")
	})
	svc := newResilienceGateway(t, []testChannel{{id: "ch_only", url: up.srv.URL}}, enabledResilience(nil))
	rec := postChat(t, svc, resilienceChatBody(false))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "third-time-lucky") || up.hits.Load() != 3 {
		t.Fatalf("transient 503s must be retried while holding, got %d (hits %d): %s", rec.Code, up.hits.Load(), rec.Body.String())
	}
}

func TestResilienceHoldCanceledByClient(t *testing.T) {
	up := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { replyOK(w, r, "never") })
	svc := newResilienceGateway(t, []testChannel{{id: "ch_only", url: up.srv.URL}}, enabledResilience(map[string]any{"max_wait_sec": 60}))
	openCircuit(svc, "ch_only", time.Minute)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(150*time.Millisecond, cancel)
	start := time.Now()
	rec := postChatCtx(ctx, svc, resilienceChatBody(true))
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("hold must end promptly on client cancel, took %v", elapsed)
	}
	if rec.Code != 499 || up.hits.Load() != 0 {
		t.Fatalf("canceled hold must not reach upstream, got %d (hits %d): %s", rec.Code, up.hits.Load(), rec.Body.String())
	}
}

func TestResilienceHoldGivesUpAtMaxWait(t *testing.T) {
	up := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { replyOK(w, r, "never") })
	svc := newResilienceGateway(t, []testChannel{{id: "ch_only", url: up.srv.URL}}, enabledResilience(map[string]any{"max_wait_sec": 1}))
	openCircuit(svc, "ch_only", time.Minute)

	start := time.Now()
	rec := postChat(t, svc, resilienceChatBody(false))
	elapsed := time.Since(start)
	if rec.Code == http.StatusOK || up.hits.Load() != 0 {
		t.Fatalf("hold must give up while the circuit stays open, got %d", rec.Code)
	}
	if elapsed < 900*time.Millisecond || elapsed > 4*time.Second {
		t.Fatalf("hold lasted %v, want about max_wait_sec=1s", elapsed)
	}
}

// ---- 3b'. Single probe on cooldown expiry (no thundering herd) ----

func TestResilienceSingleProbeOnCooldownExpiry(t *testing.T) {
	release := make(chan struct{})
	up := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, hit int) {
		if hit == 1 {
			<-release // the probe is slow: everybody else must keep waiting meanwhile
		}
		replyOK(w, r, "probe-ok")
	})
	svc := newResilienceGateway(t, []testChannel{{id: "ch_only", url: up.srv.URL}}, enabledResilience(map[string]any{"max_wait_sec": 10}))
	openCircuit(svc, "ch_only", 150*time.Millisecond)

	const clients = 8
	codes := make([]int, clients)
	var wg sync.WaitGroup
	for i := 0; i < clients; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = postChat(t, svc, resilienceChatBody(false)).Code
		}(i)
	}

	deadline := time.Now().Add(3 * time.Second)
	for up.hits.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if up.hits.Load() != 1 {
		t.Fatalf("expected exactly one probe once the cooldown expired, hits=%d", up.hits.Load())
	}
	// While the probe is in flight the other held requests keep polling but must not hit upstream.
	time.Sleep(400 * time.Millisecond)
	if got := up.hits.Load(); got != 1 {
		t.Fatalf("thundering herd: %d upstream hits while the probe was in flight", got)
	}
	close(release)
	wg.Wait()

	for i, code := range codes {
		if code != http.StatusOK {
			t.Fatalf("client %d got %d after the probe succeeded", i, code)
		}
	}
	if up.hits.Load() != clients {
		t.Fatalf("upstream hits = %d, want %d (one probe + the rest after recovery)", up.hits.Load(), clients)
	}
}

// ---- 3c. Token Market Grant stays fail-closed ----

func TestResilienceKeepsGrantFailClosed(t *testing.T) {
	relay, capture := newMarketRelay(t, nil, http.StatusServiceUnavailable)
	upstream, byok := newRecordingUpstream(t, "/v1/chat/completions", "byok-should-not-be-used")
	svc := newIntegrationGateway(t, writeIntegrationConfig(t, upstream.URL, map[string]any{
		"rtk_enabled":              false,
		"caveman_enabled":          false,
		"selected_grant_id":        "grt_resilience",
		"selected_grant_relay_url": relay.URL,
		"grant_fallback_to_byok":   false,
		"agent_resilience":         enabledResilience(nil),
	}))

	rec := postChat(t, svc, `{"model":"test-model","messages":[{"role":"user","content":"ping"}]}`)
	if rec.Code == http.StatusOK {
		t.Fatalf("grant failure must stay fail-closed with resilience mode on: %s", rec.Body.String())
	}
	byok.mu.Lock()
	byokHits := len(byok.bodies)
	byok.mu.Unlock()
	if byokHits != 0 {
		t.Fatalf("resilience mode must not fall back to BYOK when a grant fails (hits %d)", byokHits)
	}
	if n := len(capture.bodies); n != 1 {
		t.Fatalf("grant relay hits = %d, want 1 (no hold/retry on the grant path)", n)
	}
}

// ---- helpers ----

func TestHoldWaitBounds(t *testing.T) {
	deadline := time.Now().Add(time.Second)
	if w := holdWait(500*time.Millisecond, time.Time{}, deadline); w != 500*time.Millisecond {
		t.Fatalf("no recovery time: wait = %v, want the backoff", w)
	}
	if w := holdWait(500*time.Millisecond, time.Now().Add(100*time.Millisecond), deadline); w > 110*time.Millisecond || w < 80*time.Millisecond {
		t.Fatalf("known recovery time: wait = %v, want about 100ms", w)
	}
	if w := holdWait(500*time.Millisecond, time.Now().Add(-time.Second), deadline); w != minHoldWait {
		t.Fatalf("past recovery time: wait = %v, want the minimum %v", w, minHoldWait)
	}
	if w := holdWait(5*time.Second, time.Time{}, deadline); w > time.Second {
		t.Fatalf("wait must be capped by the deadline, got %v", w)
	}
	if w := holdWait(time.Second, time.Time{}, time.Now().Add(-time.Millisecond)); w != 0 {
		t.Fatalf("past deadline: wait = %v, want 0", w)
	}
}
