package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"seasagi/e2etest/harness"
)

// communityEnvTuned is like communityEnv but allows tuning relay/platform env vars before startup
// (e.g. tightening RATE_LIMIT_RPM per case). The tuning must happen before Start.
func communityEnvTuned(t *testing.T, upstreamURL string, tune func(*harness.Env)) *harness.Env {
	t.Helper()
	env := harness.NewCommunityEnv(t)
	if tune != nil {
		tune(env)
	}
	harness.SeedCommunityRelayChannel(t, env, upstreamURL)
	harness.Start(t, env)
	return env
}

// TestCommunityRelayRateLimit relay data-plane token-bucket rate limiting: with RATE_LIMIT_RPM=2 the first two pass and the third gets 429.
// Assert that the limited_key in the 429 body points at the logged-in user dimension rather than a broad IP dimension.
func TestCommunityRelayRateLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := communityEnvTuned(t, up.URL(), func(e *harness.Env) {
		e.SetRelayEnv("RATE_LIMIT_RPM", "2")
	})
	api := harness.NewClient(env.PlatformURL)
	relay := harness.NewClient(env.RelayURL)
	token := api.Register(t, "community-ratelimit@example.com", "community-password-123")

	body := map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}
	for i := 1; i <= 2; i++ {
		if resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, token); resp.Status != http.StatusOK {
			t.Fatalf("第 %d 次请求: 期望 200 实际 %d: %s", i, resp.Status, resp.Raw)
		}
	}
	limited := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, token)
	if limited.Status != http.StatusTooManyRequests {
		t.Fatalf("第 3 次请求: 期望 429 实际 %d: %s", limited.Status, limited.Raw)
	}
	if got := limited.String("type"); got != "rate_limit_error" {
		t.Fatalf("429 type = %q，期望 rate_limit_error: %s", got, limited.Raw)
	}
	if key := limited.String("limited_key"); !strings.HasPrefix(key, "user:") {
		t.Fatalf("limited_key = %q，期望 user:<id> 维度: %s", key, limited.Raw)
	}
}

// TestCommunityRelayTrace tracing loop: a business request echoes X-Trace-Id and can be queried by trace_id and by user_id.
func TestCommunityRelayTrace(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := communityEnv(t, up.URL())
	api := harness.NewClient(env.PlatformURL)
	relay := harness.NewClient(env.RelayURL)
	token := api.Register(t, "community-trace@example.com", "community-password-123")

	profile := api.DoJSON(t, http.MethodGet, "/api/v1/user/profile", nil, token)
	userID, _ := profile.Get("user_id").(string)
	if userID == "" {
		t.Fatalf("profile 未返回 user_id: %s", profile.Raw)
	}

	resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "trace-me"}},
	}, token)
	if resp.Status != http.StatusOK {
		t.Fatalf("业务请求: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}
	traceID := resp.Header.Get("X-Trace-Id")
	if traceID == "" {
		t.Fatal("响应缺少 X-Trace-Id 头")
	}

	// Traces are persisted asynchronously in batches and Flush runs before querying; polling is still used here to eliminate write races.
	var got *harness.Response
	for i := 0; i < 30; i++ {
		got = relay.DoJSON(t, http.MethodGet, "/ops/traces/"+traceID, nil, env.AdminSecret)
		if got.Status == http.StatusOK {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got.Status != http.StatusOK {
		t.Fatalf("按 trace_id 查询: 期望 200 实际 %d: %s", got.Status, got.Raw)
	}
	if got.String("trace_id") != traceID {
		t.Fatalf("trace_id 不匹配: 期望 %s 实际 %s", traceID, got.String("trace_id"))
	}
	if got.String("model") != "gpt-4o-mini" {
		t.Fatalf("trace model = %q，期望 gpt-4o-mini", got.String("model"))
	}
	if got.String("channel_id") != "e2e_community" {
		t.Fatalf("trace channel_id = %q，期望 e2e_community", got.String("channel_id"))
	}
	if code, _ := got.Get("status_code").(float64); code != 200 {
		t.Fatalf("trace status_code = %v，期望 200", got.Get("status_code"))
	}

	// The same trace record should be queryable by user dimension.
	list := relay.DoJSON(t, http.MethodGet, "/ops/traces?user_id="+userID, nil, env.AdminSecret)
	if list.Status != http.StatusOK {
		t.Fatalf("按 user_id 查询: 期望 200 实际 %d: %s", list.Status, list.Raw)
	}
	if !strings.Contains(list.Raw, traceID) {
		t.Fatalf("按 user_id 的追踪列表未包含 %s: %s", traceID, list.Raw)
	}
}

// findAlert finds an alert for the given channel + type + severity in the /ops/alerts response.
func findAlert(resp *harness.Response, channelID, alertType string) map[string]any {
	alerts, _ := resp.Get("alerts").([]any)
	for _, raw := range alerts {
		a, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if a["channel_id"] == channelID && a["type"] == alertType {
			return a
		}
	}
	return nil
}

// TestCommunityRelayOpsHealthOverviewAlerts ops observability: overview, channel health, and alerts change with read-only state.
func TestCommunityRelayOpsHealthOverviewAlerts(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := communityEnv(t, up.URL())
	relay := harness.NewClient(env.RelayURL)

	// Overview: the channel total should be 1, and healthy plus unhealthy equals the total.
	overview := relay.DoJSON(t, http.MethodGet, "/ops/overview", nil, env.AdminSecret)
	if overview.Status != http.StatusOK {
		t.Fatalf("overview: 期望 200 实际 %d: %s", overview.Status, overview.Raw)
	}
	channels, _ := overview.Get("channels").(map[string]any)
	total, _ := channels["total"].(float64)
	healthy, _ := channels["healthy"].(float64)
	unhealthy, _ := channels["unhealthy"].(float64)
	if total != 1 {
		t.Fatalf("overview channels.total = %v，期望 1: %s", channels["total"], overview.Raw)
	}
	if healthy+unhealthy != total {
		t.Fatalf("overview 健康数 %v + 非健康数 %v != 总数 %v", healthy, unhealthy, total)
	}

	// Channel health list: should contain the injected channel with a healthy field.
	health := relay.DoJSON(t, http.MethodGet, "/ops/channels/health", nil, env.AdminSecret)
	if health.Status != http.StatusOK {
		t.Fatalf("channels/health: 期望 200 实际 %d: %s", health.Status, health.Raw)
	}
	items, _ := health.Get("data").([]any)
	found := false
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if ok && item["channel_id"] == "e2e_community" {
			found = true
			if _, has := item["healthy"]; !has {
				t.Fatalf("通道健康项缺少 healthy 字段: %v", item)
			}
		}
	}
	if !found {
		t.Fatalf("通道健康列表未包含 e2e_community: %s", health.Raw)
	}

	// The baseline alert structure is valid.
	baseline := relay.DoJSON(t, http.MethodGet, "/ops/alerts", nil, env.AdminSecret)
	if baseline.Status != http.StatusOK {
		t.Fatalf("alerts: 期望 200 实际 %d: %s", baseline.Status, baseline.Raw)
	}
	if _, ok := baseline.Get("alerts").([]any); !ok {
		t.Fatalf("alerts 响应缺少 alerts 数组: %s", baseline.Raw)
	}

	// After switching to read-only a warning/read_only alert should appear and disappear after restoring.
	ro := relay.DoJSON(t, http.MethodPut, "/ops/channels/e2e_community/read-only",
		map[string]any{"read_only": true}, env.AdminSecret)
	if ro.Status != http.StatusOK {
		t.Fatalf("置只读: 期望 200 实际 %d: %s", ro.Status, ro.Raw)
	}
	alerted := relay.DoJSON(t, http.MethodGet, "/ops/alerts", nil, env.AdminSecret)
	if a := findAlert(alerted, "e2e_community", "read_only"); a == nil || a["severity"] != "warning" {
		t.Fatalf("只读后未出现 warning/read_only 告警: %s", alerted.Raw)
	}

	restore := relay.DoJSON(t, http.MethodPut, "/ops/channels/e2e_community/read-only",
		map[string]any{"read_only": false}, env.AdminSecret)
	if restore.Status != http.StatusOK {
		t.Fatalf("取消只读: 期望 200 实际 %d: %s", restore.Status, restore.Raw)
	}
	cleared := relay.DoJSON(t, http.MethodGet, "/ops/alerts", nil, env.AdminSecret)
	if a := findAlert(cleared, "e2e_community", "read_only"); a != nil {
		t.Fatalf("取消只读后仍存在 read_only 告警: %s", cleared.Raw)
	}
}

// TestCommunityRelayOpsGovernance ops governance: read-only affects routing, weight/gray are writable,
// and the per-key rate-limit policy is configurable while missing parameters return 400.
func TestCommunityRelayOpsGovernance(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	up.SetContent("pong-gov")
	env := communityEnv(t, up.URL())
	api := harness.NewClient(env.PlatformURL)
	relay := harness.NewClient(env.RelayURL)
	token := api.Register(t, "community-gov@example.com", "community-password-123")

	body := map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}

	// Baseline forwarding works.
	if resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, token); resp.Status != http.StatusOK {
		t.Fatalf("基线转发: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}

	// Read-only: routing skips the read-only channel → 400 (no available upstream).
	if resp := relay.DoJSON(t, http.MethodPut, "/ops/channels/e2e_community/read-only",
		map[string]any{"read_only": true}, env.AdminSecret); resp.Status != http.StatusOK {
		t.Fatalf("置只读: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}
	if resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, token); resp.Status != http.StatusBadRequest {
		t.Fatalf("只读后转发: 期望 400（无可用通道）实际 %d: %s", resp.Status, resp.Raw)
	}
	// Forwarding resumes after read-only is cleared.
	if resp := relay.DoJSON(t, http.MethodPut, "/ops/channels/e2e_community/read-only",
		map[string]any{"read_only": false}, env.AdminSecret); resp.Status != http.StatusOK {
		t.Fatalf("取消只读: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}
	if resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, token); resp.Status != http.StatusOK {
		t.Fatalf("取消只读后转发: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}

	// Weight and gray write endpoints.
	weight := relay.DoJSON(t, http.MethodPut, "/ops/channels/e2e_community/weight",
		map[string]any{"weight": 10}, env.AdminSecret)
	if weight.Status != http.StatusOK {
		t.Fatalf("设置权重: 期望 200 实际 %d: %s", weight.Status, weight.Raw)
	}
	if w, _ := weight.Get("weight").(float64); w != 10 {
		t.Fatalf("weight = %v，期望 10", weight.Get("weight"))
	}
	gray := relay.DoJSON(t, http.MethodPut, "/ops/channels/e2e_community/gray",
		map[string]any{"gray_percent": 5}, env.AdminSecret)
	if gray.Status != http.StatusOK {
		t.Fatalf("设置灰度: 期望 200 实际 %d: %s", gray.Status, gray.Raw)
	}
	if g, _ := gray.Get("gray_percent").(float64); g != 5 {
		t.Fatalf("gray_percent = %v，期望 5", gray.Get("gray_percent"))
	}

	// Per-key rate-limit policy: a valid config succeeds and a missing key returns 400.
	policy := relay.DoJSON(t, http.MethodPut, "/ops/rate-limit/policies",
		map[string]any{"key": "user:demo", "rpm": 120}, env.AdminSecret)
	if policy.Status != http.StatusOK {
		t.Fatalf("设置限流策略: 期望 200 实际 %d: %s", policy.Status, policy.Raw)
	}
	if policy.String("status") != "ok" {
		t.Fatalf("限流策略 status = %q，期望 ok: %s", policy.String("status"), policy.Raw)
	}
	bad := relay.DoJSON(t, http.MethodPut, "/ops/rate-limit/policies",
		map[string]any{"rpm": 120}, env.AdminSecret)
	if bad.Status != http.StatusBadRequest {
		t.Fatalf("缺 key 的限流策略: 期望 400 实际 %d: %s", bad.Status, bad.Raw)
	}
}
