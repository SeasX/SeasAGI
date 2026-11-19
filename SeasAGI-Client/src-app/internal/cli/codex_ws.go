package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"
)

// CodexWSConfig is the Codex WebSocket config parameters.
type CodexWSConfig struct {
	BaseURL           string            // OmniRoute local base URL
	Model             string            // bare model ID (with the provider prefix removed)
	ProviderName      string            // model_provider name
	APIKeyEnvName     string            // env var name for the API key
	APIKey            string            // API key value
	CodexHome         string            // CODEX_HOME isolation directory
	TrustDir          string            // trusted directory
	ExtraProviderOpts map[string]string // extra provider options
}

// DefaultCodexWSConfig returns the default config.
func DefaultCodexWSConfig() CodexWSConfig {
	homeDir, _ := os.UserHomeDir()
	return CodexWSConfig{
		BaseURL:       "http://127.0.0.1:20128/v1",
		Model:         "gpt-5.5",
		ProviderName:  "omniroute-local",
		APIKeyEnvName: "OMNIROUTE_LOCAL_KEY",
		APIKey:        "local",
		CodexHome:     filepath.Join(homeDir, ".codex-ws"),
		TrustDir:      homeDir,
	}
}

// codexConfigTemplate is the config.toml template.
const codexConfigTemplate = `# 由 SeasAGI 生成 — Codex WebSocket 隔离配置
model = "{{.Model}}"
model_provider = "{{.ProviderName}}"

[model_providers.{{.ProviderName}}]
name = "SeasAGI Local (WS)"
base_url = "{{.BaseURL}}"
wire_api = "responses"
supports_websockets = true
env_key = "{{.APIKeyEnvName}}"
{{range $key, $val := .ExtraProviderOpts}}{{$key}} = {{$val}}
{{end}}
[projects."{{.TrustDir}}"]
trust_level = "trusted"
`

// GenerateCodexWSConfig generates the Codex WebSocket config file.
// It creates $CODEX_HOME/config.toml and returns the file path.
func GenerateCodexWSConfig(config CodexWSConfig) (string, error) {
	if config.BaseURL == "" {
		return "", fmt.Errorf("base URL 不能为空")
	}
	if config.Model == "" {
		return "", fmt.Errorf("model 不能为空")
	}
	if config.CodexHome == "" {
		return "", fmt.Errorf("CODEX_HOME 不能为空")
	}

	// Ensure the isolation directory exists; it holds the API key and is restricted to the current user.
	if err := os.MkdirAll(config.CodexHome, 0o700); err != nil {
		return "", fmt.Errorf("创建 CODEX_HOME 失败: %w", err)
	}

	// Render the template
	tmpl, err := template.New("codex-config").Parse(codexConfigTemplate)
	if err != nil {
		return "", fmt.Errorf("模板解析失败: %w", err)
	}

	configPath := filepath.Join(config.CodexHome, "config.toml")
	f, err := os.OpenFile(configPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", fmt.Errorf("创建配置文件失败: %w", err)
	}

	if err := tmpl.Execute(f, config); err != nil {
		f.Close()
		return "", fmt.Errorf("模板渲染失败: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("写入配置文件失败: %w", err)
	}
	// The existing config file may have been written with 0644 by an older version, so tighten permissions explicitly.
	if err := os.Chmod(configPath, 0o600); err != nil {
		return "", fmt.Errorf("设置配置文件权限失败: %w", err)
	}

	// Write the env var file (for source)
	envPath := filepath.Join(config.CodexHome, "env.sh")
	envContent := fmt.Sprintf(`#!/bin/bash
export %s="%s"
export CODEX_HOME="%s"
`, config.APIKeyEnvName, config.APIKey, config.CodexHome)
	if err := os.WriteFile(envPath, []byte(envContent), 0o600); err != nil {
		return "", fmt.Errorf("写入 env.sh 失败: %w", err)
	}
	if err := os.Chmod(envPath, 0o600); err != nil {
		return "", fmt.Errorf("设置 env.sh 权限失败: %w", err)
	}

	return configPath, nil
}

// StripProviderPrefix removes the provider prefix from a model ID.
// e.g. "codex/gpt-5.5" → "gpt-5.5", "openai/gpt-4" → "gpt-4".
// Returns it unchanged if there is no prefix.
func StripProviderPrefix(modelID string) string {
	idx := strings.Index(modelID, "/")
	if idx == -1 {
		return modelID
	}
	return modelID[idx+1:]
}

// ValidateCodexWSConfig validates the config.
func ValidateCodexWSConfig(config CodexWSConfig) error {
	if config.BaseURL == "" {
		return fmt.Errorf("base URL 不能为空")
	}
	if config.Model == "" {
		return fmt.Errorf("model 不能为空")
	}
	if config.ProviderName == "" {
		return fmt.Errorf("provider name 不能为空")
	}
	if config.APIKeyEnvName == "" {
		return fmt.Errorf("API key env name 不能为空")
	}
	if config.CodexHome == "" {
		return fmt.Errorf("CODEX_HOME 不能为空")
	}

	// model must be a bare model ID (without a provider prefix)
	if strings.Contains(config.Model, "/") {
		return fmt.Errorf("model 应为纯模型 ID，不应包含 provider 前缀: %s", config.Model)
	}

	return nil
}

// LoadCodexWSConfig loads the config from environment variables.
func LoadCodexWSConfig() CodexWSConfig {
	config := DefaultCodexWSConfig()

	if v := os.Getenv("OMNIROUTE_WS_BASE"); v != "" {
		config.BaseURL = v
	}
	if v := os.Getenv("OMNIROUTE_WS_MODEL"); v != "" {
		config.Model = StripProviderPrefix(v)
	}
	if v := os.Getenv("CODEX_WS_HOME"); v != "" {
		config.CodexHome = v
	}
	if v := os.Getenv("OMNIROUTE_LOCAL_KEY"); v != "" {
		config.APIKey = v
	}

	return config
}
