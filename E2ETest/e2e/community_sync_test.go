package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"seasagi/e2etest/harness"
)

// waitForCond 轮询条件成立（最多 timeout），用于等待周期性同步/异步回传生效。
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

// TestCommunityChannelSyncFromControlPlane 验证 §11.1：平台管理面配置的通道会被
// 合并进 relay 本地 store，从而打通「控制面配置 → 数据面选路」的链路。
// 快照不含凭证，因此合并后的通道 has_api_key 必须为 false（不得凭空获得密钥）。
func TestCommunityChannelSyncFromControlPlane(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	// 不注入本地通道：仅依赖控制面快照合并。
	env := communityEnvTuned(t, up.URL(), func(e *harness.Env) {
		e.SetRelayEnv("POLICY_CACHE_SEC", "1")
		e.SetRelayEnv("CHANNEL_SYNC_INTERVAL_SEC", "1")
	})
	api := harness.NewClient(env.PlatformURL)
	relay := harness.NewClient(env.RelayURL)

	// 管理面创建一条平台通道，指向假上游。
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

	// relay 周期性拉快照并合并；等待本地 /ops/channels 出现该通道。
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

	// 合并通道不得携带凭证（快照本身不含 api_key）。
	ch := findChannelEntry(t, relay, env.AdminSecret, "cp_sync_ch")
	if ch == nil {
		t.Fatalf("未能定位 cp_sync_ch 通道条目: %s", lastRaw)
	}
	if has, _ := ch["has_api_key"].(bool); has {
		t.Fatalf("控制面合并通道不应携带凭证: %v", ch)
	}
}

// findChannelEntry 从 /ops/channels 的 data 数组中按 channel_id 取出条目。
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

// TestCommunityUsageReportedToPlatform 验证 §11.2：relay 转发成功后异步把用量回传平台，
// 平台管理面按 user_id 统计的 total_requests 可见。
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

	// 基线：转发前该用户请求数为 0。
	baseline := api.DoJSON(t, http.MethodGet, "/api/v1/admin/usage/stats?user_id="+userID, nil, env.AdminSecret)
	if baseline.Status != http.StatusOK {
		t.Fatalf("基线用量统计: 期望 200 实际 %d: %s", baseline.Status, baseline.Raw)
	}

	// 发起两次业务转发。
	for i := 0; i < 2; i++ {
		resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", map[string]any{
			"model":    "gpt-4o-mini",
			"messages": []map[string]string{{"role": "user", "content": "usage"}},
		}, token)
		if resp.Status != http.StatusOK {
			t.Fatalf("第 %d 次转发: 期望 200 实际 %d: %s", i+1, resp.Status, resp.Raw)
		}
	}

	// 异步回传：轮询直到平台统计到至少 2 次请求。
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

// TestCommunityRelayFourProtocols 四协议矩阵：embeddings / rerank / images / speech / transcriptions
// 均按各自上游路径转发并被原样透传。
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

	// 转写走 multipart。
	trans := relay.DoMultipart(t, "/relay/audio/transcriptions",
		map[string]string{"model": "gpt-4o-mini"}, "audio.wav", "RIFF-fake-audio", token)
	if trans.Status != http.StatusOK {
		t.Fatalf("POST /relay/audio/transcriptions: 期望 200 实际 %d: %s", trans.Status, trans.Raw)
	}

	// 断言上游收到的路径与数量。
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

// TestCommunityRelayBreakerSkipsUnhealthy 上游 5xx 会把通道标记为不健康并从选路中跳过；
// 上游恢复且健康检查通过后通道自动恢复转发。
//
// 注意：请求路径上的 5xx 会立即把通道置为不健康（UpdateHealth 直接覆盖 Healthy），
// 连续失败计数阈值（3）只作用于后台健康检查的探测结果。
func TestCommunityRelayBreakerSkipsUnhealthy(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := communityEnvTuned(t, up.URL(), func(e *harness.Env) {
		// 健康检查周期缩短到 1s，让恢复可被观察到。
		e.SetRelayEnv("HEALTH_CHECK_INTERVAL_SEC", "1")
	})
	api := harness.NewClient(env.PlatformURL)
	relay := harness.NewClient(env.RelayURL)
	token := api.Register(t, "community-breaker@example.com", "community-password-123")

	body := map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}

	// 先等初始健康探测把通道标记为健康（本地通道从 JSON 加载时 Healthy 默认 false）。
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

	// 基线：健康时可转发。
	if resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, token); resp.Status != http.StatusOK {
		t.Fatalf("基线转发: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}

	// 上游开始返回 5xx，一次 5xx 即把通道置为不健康。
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

	// 不健康通道被选路跳过 → 400（无可用上游）。
	if resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, token); resp.Status != http.StatusBadRequest {
		t.Fatalf("通道不健康后转发: 期望 400 实际 %d: %s", resp.Status, resp.Raw)
	}

	// 上游恢复；1s 周期健康检查应把通道恢复为健康。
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

// findChannelHealth 从 /ops/channels/health 的 data 数组中按 channel_id 取出条目。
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
