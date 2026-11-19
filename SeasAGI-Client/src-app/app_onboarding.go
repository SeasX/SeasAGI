package main

import "fmt"

// === ENH-9 T5: Agent onboarding wizard ===
// Generates copy-paste-ready configuration snippets for Claude Code / Cursor / Codex,
// pointing their calls at the local gateway (base_url + local access token).

// GetAgentOnboardingConfigs returns the onboarding configuration for each agent client.
// Tokens are provided as placeholders; the actual value comes from "Copy local token", keeping plaintext out of the rendering layer.
func (a *App) GetAgentOnboardingConfigs() map[string]any {
	port := a.configSvc.GetConfig().ListenPort
	if port <= 0 {
		port = 4318
	}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d/v1", port)

	return map[string]any{
		"base_url":          baseURL,
		"token_hint":        "点击「复制本地令牌」后替换配置中的 $SEASAGI_TOKEN",
		"token_placeholder": "$SEASAGI_TOKEN",
		"claude_code": map[string]any{
			"env": map[string]string{
				"ANTHROPIC_BASE_URL":   baseURL,
				"ANTHROPIC_AUTH_TOKEN": "$SEASAGI_TOKEN",
			},
			"hint": "写入 shell 配置或 ~/.claude/settings.json 的 env 字段",
		},
		"cursor": map[string]any{
			"openai": map[string]string{
				"baseUrl": baseURL,
				"apiKey":  "$SEASAGI_TOKEN",
			},
			"hint": "在 Cursor 设置的 Models → OpenAI API 中填入以上两项",
		},
		"codex": map[string]any{
			"config_toml": fmt.Sprintf("[model_providers.seasagi]\nname = \"SeasAGI\"\nbase_url = \"%s\"\nenv_key = \"SEASAGI_TOKEN\"\n", baseURL),
			"hint":        "写入 ~/.codex/config.toml，并导出 SEASAGI_TOKEN",
		},
	}
}
