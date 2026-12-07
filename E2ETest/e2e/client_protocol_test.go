package e2e

import (
	"net/http"
	"strings"
	"testing"

	"seasagi/e2etest/harness"
)

// TestClientProtocolMatrix four inbound client protocols → converted to the OpenAI-compatible upstream → converted back to the source protocol.
// Only public contracts are asserted: inbound 200, the response contains the upstream content, and the upstream received exactly one /v1/chat/completions.
func TestClientProtocolMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	up.SetContent("pong-proto")
	env := harness.NewClientEnv(t, up.URL())
	harness.StartClient(t, env)
	gw := harness.NewClient(env.GatewayURL)

	cases := []struct {
		name string
		path string
		body map[string]any
	}{
		{
			name: "openai-chat",
			path: "/v1/chat/completions",
			body: map[string]any{
				"model":    "gpt-4o-mini",
				"messages": []map[string]string{{"role": "user", "content": "ping"}},
			},
		},
		{
			name: "anthropic-messages",
			path: "/v1/messages",
			body: map[string]any{
				"model":      "gpt-4o-mini",
				"max_tokens": 64,
				"messages":   []map[string]string{{"role": "user", "content": "ping"}},
			},
		},
		{
			name: "openai-responses",
			path: "/v1/responses",
			body: map[string]any{
				"model": "gpt-4o-mini",
				"input": "ping",
			},
		},
		{
			name: "gemini-generateContent",
			path: "/v1beta/models/gpt-4o-mini:generateContent",
			body: map[string]any{
				"contents": []map[string]any{{
					"role":  "user",
					"parts": []map[string]string{{"text": "ping"}},
				}},
			},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			before := up.ChatCount()
			resp := gw.DoJSON(t, http.MethodPost, tc.path, tc.body, env.Token)
			if resp.Status != http.StatusOK {
				t.Fatalf("%s: 期望 200 实际 %d: %s", tc.path, resp.Status, resp.Raw)
			}
			if !strings.Contains(resp.Raw, "pong-proto") {
				t.Fatalf("%s: 响应未包含上游内容: %s", tc.path, resp.Raw)
			}
			captures := up.ChatCaptures()
			if len(captures) != before+1 {
				t.Fatalf("%s: 上游业务请求数 %d，期望 %d", tc.path, len(captures), before+1)
			}
			last := captures[len(captures)-1]
			if last.Path != "/v1/chat/completions" {
				t.Fatalf("%s: 上游路径 = %q，期望统一为 /v1/chat/completions", tc.path, last.Path)
			}
			if !strings.Contains(last.Body, `"model":"gpt-4o-mini"`) {
				t.Fatalf("%s: 上游请求体未携带模型: %s", tc.path, last.Body)
			}
		})
	}
}
