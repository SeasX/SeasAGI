package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// CLITool defines a CLI tool config
type CLITool struct {
	Name         string `json:"name"`
	DisplayName  string `json:"display_name"`
	ConfigPath   string `json:"config_path"`
	ConfigFormat string `json:"config_format"` // json / yaml / toml
}

// SupportedTools returns the list of supported CLI tools
func SupportedTools() []CLITool {
	home, _ := os.UserHomeDir()
	return []CLITool{
		{
			Name:         "claude-code",
			DisplayName:  "Claude Code",
			ConfigPath:   filepath.Join(home, ".claude", "settings.json"),
			ConfigFormat: "json",
		},
		{
			Name:         "cursor",
			DisplayName:  "Cursor",
			ConfigPath:   filepath.Join(home, ".cursor", "settings.json"),
			ConfigFormat: "json",
		},
		{
			Name:         "windsurf",
			DisplayName:  "Windsurf",
			ConfigPath:   filepath.Join(home, ".windsurf", "settings.json"),
			ConfigFormat: "json",
		},
		{
			Name:         "cline",
			DisplayName:  "Cline",
			ConfigPath:   filepath.Join(home, ".cline", "settings.json"),
			ConfigFormat: "json",
		},
		{
			Name:         "continue",
			DisplayName:  "Continue",
			ConfigPath:   filepath.Join(home, ".continue", "config.json"),
			ConfigFormat: "json",
		},
	}
}

// SetupConfig configures the CLI tool to point at SeasAGI
func SetupConfig(toolName, gatewayURL, apiKey string) error {
	tools := SupportedTools()
	var tool *CLITool
	for i := range tools {
		if tools[i].Name == toolName {
			tool = &tools[i]
			break
		}
	}
	if tool == nil {
		return fmt.Errorf("unknown CLI tool: %s", toolName)
	}

	// Ensure the directory exists; the config contains api_key, so the dir is restricted to the current user.
	dir := filepath.Dir(tool.ConfigPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}

	// Build the config
	config := map[string]any{
		"api_base_url": gatewayURL + "/v1",
		"api_key":      apiKey,
	}

	// Read the existing config and merge it
	if existing, err := os.ReadFile(tool.ConfigPath); err == nil {
		var existingMap map[string]any
		if err := json.Unmarshal(existing, &existingMap); err == nil {
			for k, v := range config {
				existingMap[k] = v
			}
			config = existingMap
		}
	}

	// Write the config
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}

	if err := os.WriteFile(tool.ConfigPath, data, 0o600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	// The existing config file may have been written with 0644 by an older version, so tighten permissions explicitly.
	if err := os.Chmod(tool.ConfigPath, 0o600); err != nil {
		return fmt.Errorf("chmod config: %w", err)
	}

	return nil
}

// GetToolConfigPath returns the tool's config file path
func GetToolConfigPath(toolName string) (string, error) {
	tools := SupportedTools()
	for _, t := range tools {
		if t.Name == toolName {
			return t.ConfigPath, nil
		}
	}
	return "", fmt.Errorf("unknown tool: %s", toolName)
}

// IsSupported checks whether the tool is supported
func IsSupported(toolName string) bool {
	tools := SupportedTools()
	for _, t := range tools {
		if t.Name == toolName {
			return true
		}
	}
	return false
}

// PlatformSupported reports whether the current platform is supported
func PlatformSupported() bool {
	return runtime.GOOS == "darwin" || runtime.GOOS == "linux" || runtime.GOOS == "windows"
}
