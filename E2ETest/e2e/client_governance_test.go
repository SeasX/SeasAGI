package e2e

import (
	"net/http"
	"strings"
	"testing"

	"seasagi/e2etest/harness"
)

// TestClientComboFallback combo routing: when the primary step's upstream returns 500 it falls back to the standby step automatically.
func TestClientComboFallback(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	failUp := harness.NewFakeUpstream(t)
	failUp.SetFailStatus(http.StatusInternalServerError)
	okUp := harness.NewFakeUpstream(t)
	okUp.SetContent("pong-combo")

	env := harness.NewClientEnvWithConfig(t, map[string]any{
		"model_combos": []map[string]any{{
			"name":        "e2e-combo",
			"strategy":    "fallback",
			"sticky_uses": 1,
			"steps": []map[string]any{
				{"channel_id": "ch_primary", "model": "gpt-4o-mini", "step_role": "primary"},
				{"channel_id": "ch_backup", "model": "gpt-4o-mini", "step_role": "backup"},
			},
		}},
	}, []map[string]any{
		harness.ClientChannel("ch_primary", failUp.URL(), "gpt-4o-mini"),
		harness.ClientChannel("ch_backup", okUp.URL(), "gpt-4o-mini"),
	})
	harness.StartClient(t, env)

	gw := harness.NewClient(env.GatewayURL)
	resp := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", map[string]any{
		"model":    "e2e-combo",
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}, env.Token)
	if resp.Status != http.StatusOK {
		t.Fatalf("组合回退: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}
	if !strings.Contains(resp.Raw, "pong-combo") {
		t.Fatalf("响应未来自备用通道: %s", resp.Raw)
	}
	if got := failUp.ChatCount(); got == 0 {
		t.Fatal("主步骤上游未收到请求，回退路径未被触发")
	}
	if got := okUp.ChatCount(); got != 1 {
		t.Fatalf("备用通道收到 %d 次请求，期望 1 次", got)
	}
}

// TestClientRateLimit local rate limiting: with default_rpm=2 the third request is rejected with 429.
func TestClientRateLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := harness.NewClientEnvWithConfig(t, map[string]any{
		"rate_limit": map[string]any{
			"enabled":     true,
			"default_rpm": 2,
			"max_wait_ms": 0,
		},
	}, []map[string]any{
		harness.ClientChannel("e2e_client_upstream", up.URL(), "gpt-4o-mini"),
	})
	harness.StartClient(t, env)
	gw := harness.NewClient(env.GatewayURL)
	body := map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}

	for i := 1; i <= 2; i++ {
		if resp := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", body, env.Token); resp.Status != http.StatusOK {
			t.Fatalf("第 %d 个请求: 期望 200 实际 %d: %s", i, resp.Status, resp.Raw)
		}
	}
	limited := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", body, env.Token)
	if limited.Status != http.StatusTooManyRequests {
		t.Fatalf("第 3 个请求: 期望 429 实际 %d: %s", limited.Status, limited.Raw)
	}
}

// TestClientPIIMasking local DLP: with PII masking enabled the upstream only sees placeholders.
func TestClientPIIMasking(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := harness.NewClientEnvWithConfig(t, map[string]any{
		"security": map[string]any{
			"pii_masking_enabled": true,
		},
	}, []map[string]any{
		harness.ClientChannel("e2e_client_upstream", up.URL(), "gpt-4o-mini"),
	})
	harness.StartClient(t, env)

	gw := harness.NewClient(env.GatewayURL)
	resp := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "contact me at alice@example.com"}},
	}, env.Token)
	if resp.Status != http.StatusOK {
		t.Fatalf("PII 脱敏请求: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}
	captures := up.ChatCaptures()
	if len(captures) != 1 {
		t.Fatalf("上游业务请求数 = %d，期望 1", len(captures))
	}
	body := captures[0].Body
	if strings.Contains(body, "alice@example.com") {
		t.Fatalf("上游收到了明文邮箱（脱敏失效）: %s", body)
	}
	if !strings.Contains(body, "[EMAIL]") {
		t.Fatalf("上游请求体缺少脱敏占位符 [EMAIL]: %s", body)
	}
}
