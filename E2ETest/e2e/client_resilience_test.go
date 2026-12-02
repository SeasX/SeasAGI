package e2e

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"seasagi/e2etest/harness"
)

// rawChatStatus 发送一次原始 chat 请求并返回状态码与响应体，不使用 t.Fatal，
// 以便在 goroutine 中安全地发起「长请求」占住并发槽位。
func rawChatStatus(gatewayURL, token, bodyJSON string) (int, string) {
	req, err := http.NewRequest(http.MethodPost, gatewayURL+"/v1/chat/completions", strings.NewReader(bodyJSON))
	if err != nil {
		return -1, err.Error()
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return -1, err.Error()
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

// TestClientStreamAbortMaps502 上游返回 200 后立即关闭、未写任何字节时，
// 客户端应把「流在首包前结束」映射为 502，而不是把空流当成功透传。
func TestClientStreamAbortMaps502(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	up.SetStreamAbort(true)
	env := harness.NewClientEnvWithConfig(t, nil, []map[string]any{
		harness.ClientChannel("e2e_client_upstream", up.URL(), "gpt-4o-mini"),
	})
	harness.StartClient(t, env)

	gw := harness.NewClient(env.GatewayURL)
	resp := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", map[string]any{
		"model":    "gpt-4o-mini",
		"stream":   true,
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}, env.Token)
	if resp.Status != http.StatusBadGateway {
		t.Fatalf("空流: 期望 502 实际 %d: %s", resp.Status, resp.Raw)
	}
	if !strings.Contains(resp.Raw, "stream ended before first content") {
		t.Fatalf("502 响应未体现空流语义: %s", resp.Raw)
	}
}

// TestClientMaxConcurrent 全局并发限流：max_concurrent=1 时第二个请求 429，
// 首个请求完成后并发槽位自动释放，后续请求恢复 200。
func TestClientMaxConcurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	// 拉长上游响应，稳定占住唯一并发槽位。
	up.SetDelay(600 * time.Millisecond)
	env := harness.NewClientEnvWithConfig(t, map[string]any{
		"rate_limit": map[string]any{
			"enabled":         true,
			"default_rpm":     1000,
			"max_concurrent":  1,
			"max_wait_ms":     0,
			"min_interval_ms": 0,
		},
	}, []map[string]any{
		harness.ClientChannel("e2e_client_upstream", up.URL(), "gpt-4o-mini"),
	})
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
	ch := make(chan result, 1)
	go func() {
		status, raw := rawChatStatus(env.GatewayURL, env.Token, bodyJSON)
		ch <- result{status: status, raw: raw}
	}()

	// 等到上游真正收到业务请求：说明网关已占用并发槽位并处于转发等待中。
	deadline := time.Now().Add(5 * time.Second)
	for up.ChatCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if up.ChatCount() == 0 {
		t.Fatal("首个长请求未到达上游，无法构造并发占满场景")
	}

	second := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", body, env.Token)
	if second.Status != http.StatusTooManyRequests {
		t.Fatalf("并发占满时第二个请求: 期望 429 实际 %d: %s", second.Status, second.Raw)
	}
	if !strings.Contains(second.Raw, "max_concurrent") {
		t.Fatalf("429 响应未指明 max_concurrent: %s", second.Raw)
	}

	first := <-ch
	if first.status != http.StatusOK {
		t.Fatalf("首个长请求: 期望 200 实际 %d: %s", first.status, first.raw)
	}

	// 槽位已释放，后续请求应恢复。
	third := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", body, env.Token)
	if third.Status != http.StatusOK {
		t.Fatalf("并发释放后请求: 期望 200 实际 %d: %s", third.Status, third.Raw)
	}
}

// TestClientComboStickyRotation 组合轮询粘性：sticky_uses=2 时前两次落在同一渠道，
// 第三次切换到另一渠道。不同请求使用不同 user 内容，规避会话级粘性干扰。
func TestClientComboStickyRotation(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	upA := harness.NewFakeUpstream(t)
	upA.SetContent("from-A")
	upB := harness.NewFakeUpstream(t)
	upB.SetContent("from-B")

	env := harness.NewClientEnvWithConfig(t, map[string]any{
		"model_combos": []map[string]any{{
			"name":        "e2e-sticky",
			"strategy":    "round_robin",
			"sticky_uses": 2,
			"steps": []map[string]any{
				{"channel_id": "ch_a", "model": "gpt-4o-mini", "step_role": "primary"},
				{"channel_id": "ch_b", "model": "gpt-4o-mini", "step_role": "backup"},
			},
		}},
	}, []map[string]any{
		harness.ClientChannel("ch_a", upA.URL(), "gpt-4o-mini"),
		harness.ClientChannel("ch_b", upB.URL(), "gpt-4o-mini"),
	})
	harness.StartClient(t, env)
	gw := harness.NewClient(env.GatewayURL)

	call := func(content string) string {
		resp := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", map[string]any{
			"model":    "e2e-sticky",
			"messages": []map[string]string{{"role": "user", "content": content}},
		}, env.Token)
		if resp.Status != http.StatusOK {
			t.Fatalf("组合请求 %q: 期望 200 实际 %d: %s", content, resp.Status, resp.Raw)
		}
		return resp.Raw
	}

	first := call("sticky-1")
	second := call("sticky-2")
	third := call("sticky-3")

	servedBy := func(raw string) string {
		switch {
		case strings.Contains(raw, "from-A"):
			return "A"
		case strings.Contains(raw, "from-B"):
			return "B"
		default:
			return "?"
		}
	}
	c1, c2, c3 := servedBy(first), servedBy(second), servedBy(third)
	if c1 != c2 {
		t.Fatalf("sticky_uses=2 时前两次应落在同一渠道，实际 %s / %s", c1, c2)
	}
	if c1 == c3 {
		t.Fatalf("第三次应轮换到另一渠道，实际仍为 %s", c3)
	}
}
