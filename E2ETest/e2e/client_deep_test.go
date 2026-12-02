package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"seasagi/e2etest/harness"
)

// TestClientChannelConcurrency 渠道级并发：channels[].max_concurrent=1 时，
// 唯一候选被占满后第二个请求返回 502（channel ... at concurrency limit）。
func TestClientChannelConcurrency(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	// 拉长上游响应，稳定占住唯一渠道槽位。
	up.SetDelay(600 * time.Millisecond)

	ch := harness.ClientChannel("e2e_client_upstream", up.URL(), "gpt-4o-mini")
	ch["max_concurrent"] = 1
	env := harness.NewClientEnvWithConfig(t, nil, []map[string]any{ch})
	harness.StartClient(t, env)
	gw := harness.NewClient(env.GatewayURL)

	body := map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "slow"}},
	}
	bodyJSON := `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"slow"}]}`

	type result struct {
		status int
		raw    string
	}
	ch1 := make(chan result, 1)
	go func() {
		status, raw := rawChatStatus(env.GatewayURL, env.Token, bodyJSON)
		ch1 <- result{status: status, raw: raw}
	}()

	// 等上游收到业务请求，确认首个请求已占住渠道槽位。
	deadline := time.Now().Add(5 * time.Second)
	for up.ChatCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if up.ChatCount() == 0 {
		t.Fatal("首个长请求未到达上游，无法构造渠道并发占满场景")
	}

	second := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", body, env.Token)
	if second.Status != http.StatusBadGateway {
		t.Fatalf("渠道并发占满时第二个请求: 期望 502 实际 %d: %s", second.Status, second.Raw)
	}
	if !strings.Contains(strings.ToLower(second.Raw), "concurrency limit") {
		t.Fatalf("502 响应未体现渠道并发语义: %s", second.Raw)
	}

	first := <-ch1
	if first.status != http.StatusOK {
		t.Fatalf("首个长请求: 期望 200 实际 %d: %s", first.status, first.raw)
	}

	// 槽位释放后恢复。
	third := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", body, env.Token)
	if third.Status != http.StatusOK {
		t.Fatalf("渠道槽位释放后请求: 期望 200 实际 %d: %s", third.Status, third.Raw)
	}
}

// TestClientMinInterval 最小请求间隔：min_interval_ms 生效时连续请求返回 429，
// 且带 Retry-After 头（对齐客户端 writeRateLimitError 契约）。
func TestClientMinInterval(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := harness.NewClientEnvWithConfig(t, map[string]any{
		"rate_limit": map[string]any{
			"enabled":         true,
			"default_rpm":     1000,
			"min_interval_ms": 5000,
			"max_concurrent":  0,
			"max_wait_ms":     0,
		},
	}, []map[string]any{
		harness.ClientChannel("e2e_client_upstream", up.URL(), "gpt-4o-mini"),
	})
	harness.StartClient(t, env)
	gw := harness.NewClient(env.GatewayURL)
	body := map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "interval"}},
	}

	first := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", body, env.Token)
	if first.Status != http.StatusOK {
		t.Fatalf("第一个请求: 期望 200 实际 %d: %s", first.Status, first.Raw)
	}

	second := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", body, env.Token)
	if second.Status != http.StatusTooManyRequests {
		t.Fatalf("最小间隔内第二个请求: 期望 429 实际 %d: %s", second.Status, second.Raw)
	}
	if !strings.Contains(second.Raw, "min_interval") {
		t.Fatalf("429 响应未指明 min_interval: %s", second.Raw)
	}
	if ra := second.Header.Get("Retry-After"); ra == "" {
		t.Fatal("429 响应缺少 Retry-After 头")
	}
}

// TestClientComboAllFailPassesUpstreamError 组合内所有步骤都失败时，
// 客户端把最后一个候选的上游错误码透传给调用方（而非统一 502）。
func TestClientComboAllFailPassesUpstreamError(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	upA := harness.NewFakeUpstream(t)
	upA.SetFailStatus(http.StatusServiceUnavailable)
	upB := harness.NewFakeUpstream(t)
	upB.SetFailStatus(http.StatusServiceUnavailable)

	env := harness.NewClientEnvWithConfig(t, map[string]any{
		"model_combos": []map[string]any{{
			"name":        "e2e-allfail",
			"strategy":    "fallback",
			"sticky_uses": 1,
			"steps": []map[string]any{
				{"channel_id": "ch_p", "model": "gpt-4o-mini", "step_role": "primary"},
				{"channel_id": "ch_b", "model": "gpt-4o-mini", "step_role": "backup"},
			},
		}},
	}, []map[string]any{
		harness.ClientChannel("ch_p", upA.URL(), "gpt-4o-mini"),
		harness.ClientChannel("ch_b", upB.URL(), "gpt-4o-mini"),
	})
	harness.StartClient(t, env)
	gw := harness.NewClient(env.GatewayURL)

	resp := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", map[string]any{
		"model":    "e2e-allfail",
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}, env.Token)
	if resp.Status != http.StatusServiceUnavailable {
		t.Fatalf("全部候选失败: 期望透传 503 实际 %d: %s", resp.Status, resp.Raw)
	}
	// 两个候选都应被尝试过。
	if upA.ChatCount() == 0 || upB.ChatCount() == 0 {
		t.Fatalf("回退未覆盖全部候选：A=%d B=%d", upA.ChatCount(), upB.ChatCount())
	}
}
