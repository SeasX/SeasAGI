package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"seasagi/e2etest/harness"
)

// waitForCond polls until the condition holds (up to timeout), used to wait for periodic sync/async reporting to take effect.
func waitForCond(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return cond()
}

// TestCommunityChannelSyncFromControlPlane verifies §11.1: channels configured on the platform admin API are
// merged into the relay's local store, wiring the "control-plane configuration → data-plane routing" path.
// Snapshots carry no credentials, so a merged channel's has_api_key must be false (a key must not appear out of nowhere).
func TestCommunityChannelSyncFromControlPlane(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	// Do not inject local channels: rely only on control-plane snapshot merging.
	env := communityEnvTuned(t, up.URL(), func(e *harness.Env) {
		e.SetRelayEnv("POLICY_CACHE_SEC", "1")
		e.SetRelayEnv("CHANNEL_SYNC_INTERVAL_SEC", "1")
	})
	api := harness.NewClient(env.PlatformURL)
	relay := harness.NewClient(env.RelayURL)

	// Create a platform channel on the admin API pointing at the fake upstream.
	created := api.DoJSON(t, http.MethodPost, "/api/v1/admin/channels", map[string]any{
		"channel_id":    "cp_sync_ch",
		"channel_type":  "platform",
		"provider_type": "openai",
		"display_name":  "CP Sync Channel",
		"base_url":      up.URL(),
		"enabled":       true,
		"models": []map[string]string{
			{"model_id": "cp-model", "model_name": "cp-model", "capability": "chat"},
		},
	}, env.AdminSecret)
	if created.Status != http.StatusCreated {
		t.Fatalf("创建平台通道: 期望 201 实际 %d: %s", created.Status, created.Raw)
	}

	// The relay pulls and merges snapshots periodically; wait for the channel to appear in the local /ops/channels.
	var lastRaw string
	ok := waitForCond(15*time.Second, func() bool {
		list := relay.DoJSON(t, http.MethodGet, "/ops/channels", nil, env.AdminSecret)
		if list.Status != http.StatusOK {
			return false
		}
		lastRaw = list.Raw
		return strings.Contains(list.Raw, "cp_sync_ch")
	})
	if !ok {
		t.Fatalf("15s 内控制面通道未被合并进 relay 本地 store；最后响应: %s", lastRaw)
	}

	// A merged channel must not carry credentials (the snapshot itself has no api_key).
	ch := findChannelEntry(t, relay, env.AdminSecret, "cp_sync_ch")
	if ch == nil {
		t.Fatalf("未能定位 cp_sync_ch 通道条目: %s", lastRaw)
	}
	if has, _ := ch["has_api_key"].(bool); has {
		t.Fatalf("控制面合并通道不应携带凭证: %v", ch)
	}
}

// findChannelEntry picks an entry by channel_id from the data array of /ops/channels.
func findChannelEntry(t *testing.T, relay *harness.Client, adminSecret, channelID string) map[string]any {
	t.Helper()
	list := relay.DoJSON(t, http.MethodGet, "/ops/channels", nil, adminSecret)
	if list.Status != http.StatusOK {
		return nil
	}
	data, _ := list.Get("data").([]any)
	for _, raw := range data {
		entry, ok := raw.(map[string]any)
		if ok && entry["channel_id"] == channelID {
			return entry
		}
	}
	return nil
}

// TestCommunityUsageReportedToPlatform verifies §11.2: after a successful forward the relay reports usage to the platform asynchronously,
// and the platform admin's per-user_id total_requests reflects it.
func TestCommunityUsageReportedToPlatform(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := communityEnv(t, up.URL())
	api := harness.NewClient(env.PlatformURL)
	relay := harness.NewClient(env.RelayURL)

	token := api.Register(t, "community-usage-report@example.com", "community-password-123")
	profile := api.DoJSON(t, http.MethodGet, "/api/v1/user/profile", nil, token)
	userID, _ := profile.Get("user_id").(string)
	if userID == "" {
		t.Fatalf("profile 未返回 user_id: %s", profile.Raw)
	}

	// Baseline: the user has 0 requests before forwarding.
	baseline := api.DoJSON(t, http.MethodGet, "/api/v1/admin/usage/stats?user_id="+userID, nil, env.AdminSecret)
	if baseline.Status != http.StatusOK {
		t.Fatalf("基线用量统计: 期望 200 实际 %d: %s", baseline.Status, baseline.Raw)
	}

	// Issue two business forwards.
	for i := 0; i < 2; i++ {
		resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", map[string]any{
			"model":    "gpt-4o-mini",
			"messages": []map[string]string{{"role": "user", "content": "usage"}},
		}, token)
		if resp.Status != http.StatusOK {
			t.Fatalf("第 %d 次转发: 期望 200 实际 %d: %s", i+1, resp.Status, resp.Raw)
		}
	}

	// Async reporting: poll until the platform has counted at least 2 requests.
	var lastRaw string
	ok := waitForCond(15*time.Second, func() bool {
		stats := api.DoJSON(t, http.MethodGet, "/api/v1/admin/usage/stats?user_id="+userID, nil, env.AdminSecret)
		if stats.Status != http.StatusOK {
			return false
		}
		lastRaw = stats.Raw
		n, _ := stats.Get("total_requests").(float64)
		return n >= 2
	})
	if !ok {
		t.Fatalf("15s 内平台未统计到 relay 回传的用量（期望 total_requests>=2）；最后响应: %s", lastRaw)
	}
}

// TestCommunityRelayFourProtocols four-protocol matrix: embeddings / rerank / images / speech / transcriptions
// are all forwarded along their respective upstream paths and passed through unchanged.
func TestCommunityRelayFourProtocols(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := communityEnv(t, up.URL())
	api := harness.NewClient(env.PlatformURL)
	relay := harness.NewClient(env.RelayURL)
	token := api.Register(t, "community-protocols@example.com", "community-password-123")

	before := up.ChatCount()

	jsonCases := []struct {
		path     string
		upstream string
		body     map[string]any
	}{
		{"/relay/embeddings", "/v1/embeddings", map[string]any{"model": "gpt-4o-mini", "input": "hello"}},
		{"/relay/rerank", "/v1/rerank", map[string]any{"model": "gpt-4o-mini", "query": "q", "documents": []string{"a", "b"}}},
		{"/relay/images/generations", "/v1/images/generations", map[string]any{"model": "gpt-4o-mini", "prompt": "a cat"}},
		{"/relay/audio/speech", "/v1/audio/speech", map[string]any{"model": "gpt-4o-mini", "input": "hi", "voice": "alloy"}},
	}
	for _, tc := range jsonCases {
		resp := relay.DoJSON(t, http.MethodPost, tc.path, tc.body, token)
		if resp.Status != http.StatusOK {
			t.Fatalf("POST %s: 期望 200 实际 %d: %s", tc.path, resp.Status, resp.Raw)
		}
	}

	// Transcription uses multipart.
	trans := relay.DoMultipart(t, "/relay/audio/transcriptions",
		map[string]string{"model": "gpt-4o-mini"}, "audio.wav", "RIFF-fake-audio", token)
	if trans.Status != http.StatusOK {
		t.Fatalf("POST /relay/audio/transcriptions: 期望 200 实际 %d: %s", trans.Status, trans.Raw)
	}

	// Assert the paths and counts received by the upstream.
	captures := up.ChatCaptures()[before:]
	seen := make(map[string]int)
	for _, c := range captures {
		seen[c.Path]++
	}
	for _, tc := range jsonCases {
		if seen[tc.upstream] != 1 {
			t.Fatalf("上游路径 %s 收到 %d 次，期望 1 次；全部捕获: %v", tc.upstream, seen[tc.upstream], seen)
		}
	}
	if seen["/v1/audio/transcriptions"] != 1 {
		t.Fatalf("上游路径 /v1/audio/transcriptions 收到 %d 次，期望 1 次；全部捕获: %v", seen["/v1/audio/transcriptions"], seen)
	}
}

// TestCommunityRelayBreakerSkipsUnhealthy an upstream 5xx marks the channel unhealthy and routing skips it;
// forwarding resumes automatically once the upstream recovers and health checks pass.
//
// Note: a 5xx on the request path marks the channel unhealthy immediately (UpdateHealth overwrites Healthy directly),
// while the consecutive-failure threshold (3) only applies to background health-check probes.
func TestCommunityRelayBreakerSkipsUnhealthy(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := communityEnvTuned(t, up.URL(), func(e *harness.Env) {
		// Shorten the health-check interval to 1s so recovery can be observed.
		e.SetRelayEnv("HEALTH_CHECK_INTERVAL_SEC", "1")
	})
	api := harness.NewClient(env.PlatformURL)
	relay := harness.NewClient(env.RelayURL)
	token := api.Register(t, "community-breaker@example.com", "community-password-123")

	body := map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}

	// First wait for the initial health probe to mark the channel healthy (Healthy defaults to false when a local channel is loaded from JSON).
	if !waitForCond(10*time.Second, func() bool {
		ch := findChannelHealth(t, relay, env.AdminSecret, "e2e_community")
		if ch == nil {
			return false
		}
		healthy, _ := ch["healthy"].(bool)
		return healthy
	}) {
		t.Fatal("初始健康探测未把通道标记为健康")
	}

	// Baseline: forwarding works while healthy.
	if resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, token); resp.Status != http.StatusOK {
		t.Fatalf("基线转发: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}

	// The upstream starts returning 5xx; a single 5xx marks the channel unhealthy.
	up.SetFailStatus(http.StatusInternalServerError)
	if resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, token); resp.Status != http.StatusInternalServerError {
		t.Fatalf("上游 5xx 时转发: 期望 500 实际 %d: %s", resp.Status, resp.Raw)
	}
	if !waitForCond(5*time.Second, func() bool {
		ch := findChannelHealth(t, relay, env.AdminSecret, "e2e_community")
		if ch == nil {
			return false
		}
		healthy, _ := ch["healthy"].(bool)
		return !healthy
	}) {
		t.Fatal("上游 5xx 后通道未被标记不健康")
	}

	// Unhealthy channels are skipped by routing → 400 (no available upstream).
	if resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, token); resp.Status != http.StatusBadRequest {
		t.Fatalf("通道不健康后转发: 期望 400 实际 %d: %s", resp.Status, resp.Raw)
	}

	// The upstream recovers; the 1s health check should mark the channel healthy again.
	up.SetFailStatus(0)
	if !waitForCond(10*time.Second, func() bool {
		ch := findChannelHealth(t, relay, env.AdminSecret, "e2e_community")
		if ch == nil {
			return false
		}
		healthy, _ := ch["healthy"].(bool)
		return healthy
	}) {
		t.Fatal("上游恢复后通道未自动恢复健康")
	}

	if resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, token); resp.Status != http.StatusOK {
		t.Fatalf("恢复后转发: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}
}

// findChannelHealth picks an entry by channel_id from the data array of /ops/channels/health.
func findChannelHealth(t *testing.T, relay *harness.Client, adminSecret, channelID string) map[string]any {
	t.Helper()
	resp := relay.DoJSON(t, http.MethodGet, "/ops/channels/health", nil, adminSecret)
	if resp.Status != http.StatusOK {
		return nil
	}
	data, _ := resp.Get("data").([]any)
	for _, raw := range data {
		entry, ok := raw.(map[string]any)
		if ok && entry["channel_id"] == channelID {
			return entry
		}
	}
	return nil
}
