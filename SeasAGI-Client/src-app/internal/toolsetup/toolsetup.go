// Package toolsetup configures third-party coding tools (Claude Code, Codex,
// OpenCode, GitHub Copilot, Cursor, Trae, Cline, Qoder, Hermes Agent, OpenClaw,
// WorkBuddy) to talk to the SeasAGI local gateway.
//
// Writable tools get a real config file with merge semantics, a backup and a
// reversible apply. Guided tools (GUI/encrypted-SQLite managed) only produce a
// copy-ready parameter snippet and are never written to disk.
//
// Tokens are never returned by Inspect: display snippets use a placeholder, and
// callers that need the real value must use SnippetWithToken (written straight
// to the clipboard by the backend).
package toolsetup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Tool identifies a supported coding tool.
type Tool string

const (
	ToolClaudeCode Tool = "claude-code"
	ToolCodex      Tool = "codex"
	ToolOpenCode   Tool = "opencode"
	ToolCopilot    Tool = "copilot"
	ToolCursor     Tool = "cursor"
	ToolTrae       Tool = "trae"
	ToolCline      Tool = "cline"
	ToolQoder      Tool = "qoder"
	ToolHermes     Tool = "hermes"
	ToolOpenClaw   Tool = "openclaw"
	ToolWorkBuddy  Tool = "workbuddy"
	ToolFreebuff   Tool = "freebuff"

	// PlaceholderToken is shown in display snippets so the real gateway token
	// never reaches the rendering layer (CL-S5).
	PlaceholderToken = "<SEASAGI_TOKEN>"

	// DefaultModel is used when the caller does not pick one.
	DefaultModel = "gpt-4o-mini"

	// CodexEnvKey is the environment variable Codex reads the gateway token from.
	CodexEnvKey = "SEASAGI_API_KEY"

	backupSuffix = ".seasagi.bak"
	metaSuffix   = ".meta.json"

	blockStart = "# >>> SeasAGI >>>"
	blockEnd   = "# <<< SeasAGI <<<"
)

// Strategy describes how a tool is configured.
type Strategy string

const (
	StrategyJSON   Strategy = "json"
	StrategyTOML   Strategy = "toml"
	StrategyYAML   Strategy = "yaml"
	StrategyGuided Strategy = "guided"
)

// Sentinel errors. Callers can use errors.Is while surfacing the message.
var (
	ErrUnsupportedTool        = errors.New("toolsetup: unsupported tool")
	ErrInvalidOptions         = errors.New("toolsetup: invalid options")
	ErrInvalidConfig          = errors.New("toolsetup: existing config has an unexpected shape")
	ErrConflictingConfig      = errors.New("toolsetup: config already defines conflicting keys; merge manually")
	ErrGuidedOnly             = errors.New("toolsetup: this tool must be configured through its own UI")
	ErrNotConnected           = errors.New("toolsetup: tool is not connected")
	ErrBackupMissing          = errors.New("toolsetup: backup metadata missing")
	ErrBackupCorrupted        = errors.New("toolsetup: backup does not match recorded hash")
	ErrConcurrentModification = errors.New("toolsetup: config was modified after apply; refusing to overwrite")
)

// Options describes the target environment and gateway coordinates.
type Options struct {
	HomeDir     string // empty means os.UserHomeDir()
	GatewayRoot string // e.g. http://127.0.0.1:4318 (no trailing slash, no /v1)
	Token       string // local gateway token; required by Apply and SnippetWithToken
	Model       string // model written into provider configs
}

// Status is a credential-free view of one tool's setup state.
type Status struct {
	Tool          Tool     `json:"tool"`
	Strategy      Strategy `json:"strategy"`
	Writable      bool     `json:"writable"`
	ConfigPath    string   `json:"configPath"`
	Exists        bool     `json:"exists"`
	Connected     bool     `json:"connected"`
	Drifted       bool     `json:"drifted"`
	BackupPath    string   `json:"backupPath,omitempty"`
	Language      string   `json:"language"`
	ConfigSnippet string   `json:"configSnippet"`
	EnvSnippet    string   `json:"envSnippet,omitempty"`
}

type backupMeta struct {
	Tool          Tool   `json:"tool"`
	ConfigPath    string `json:"config_path"`
	Existed       bool   `json:"existed"`
	GatewayRoot   string `json:"gateway_root"`
	OriginalHash  string `json:"original_hash"`
	ConnectedHash string `json:"connected_hash"`
	OriginalMode  uint32 `json:"original_mode"`
}

// Tools returns the supported tools in display order (writable first).
func Tools() []Tool {
	return []Tool{
		ToolClaudeCode, ToolCodex, ToolOpenCode, ToolCopilot,
		ToolHermes, ToolOpenClaw, ToolWorkBuddy,
		ToolCursor, ToolTrae, ToolCline, ToolQoder, ToolFreebuff,
	}
}

func strategyFor(tool Tool) Strategy {
	switch tool {
	case ToolCodex:
		return StrategyTOML
	case ToolHermes:
		return StrategyYAML
	case ToolCursor, ToolTrae, ToolCline, ToolQoder, ToolFreebuff:
		return StrategyGuided
	default:
		return StrategyJSON
	}
}

func isWritable(tool Tool) bool { return strategyFor(tool) != StrategyGuided }

func languageFor(tool Tool) string {
	switch strategyFor(tool) {
	case StrategyTOML:
		return "toml"
	case StrategyYAML:
		return "yaml"
	case StrategyGuided:
		return "text"
	default:
		return "json"
	}
}

// guidedAppRelPath returns the app directory used to detect a guided tool.
func guidedAppRelPath(tool Tool) []string {
	switch tool {
	case ToolCursor:
		if runtime.GOOS == "darwin" {
			return []string{"Library", "Application Support", "Cursor"}
		}
		if runtime.GOOS == "windows" {
			return []string{"AppData", "Roaming", "Cursor"}
		}
		return []string{".config", "Cursor"}
	case ToolTrae:
		return []string{".trae"}
	case ToolCline:
		return []string{".cline"}
	case ToolQoder:
		return []string{".qoder"}
	case ToolFreebuff:
		return []string{".freebuff"}
	default:
		return nil
	}
}

func configRelPath(tool Tool) ([]string, error) {
	switch tool {
	case ToolClaudeCode:
		return []string{".claude", "settings.json"}, nil
	case ToolCodex:
		return []string{".codex", "config.toml"}, nil
	case ToolOpenCode:
		return []string{".config", "opencode", "opencode.json"}, nil
	case ToolCopilot:
		return append(vscodeUserRelPath(), "chatLanguageModels.json"), nil
	case ToolHermes:
		return []string{".hermes", "config.yaml"}, nil
	case ToolOpenClaw:
		return []string{".openclaw", "openclaw.json"}, nil
	case ToolWorkBuddy:
		if dir := strings.TrimSpace(os.Getenv("WORKBUDDY_CONFIG_DIR")); dir != "" {
			return []string{dir, "models.json"}, nil
		}
		return []string{".workbuddy-ai", "models.json"}, nil
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedTool, tool)
	}
}

func vscodeUserRelPath() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"Library", "Application Support", "Code", "User"}
	case "windows":
		return []string{"AppData", "Roaming", "Code", "User"}
	default:
		return []string{".config", "Code", "User"}
	}
}

func resolveHome(opts Options) (string, error) {
	home := strings.TrimSpace(opts.HomeDir)
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("toolsetup: resolve home dir: %w", err)
		}
	}
	return home, nil
}

func resolvePath(tool Tool, opts Options) (string, error) {
	parts, err := configRelPath(tool)
	if err != nil {
		return "", err
	}
	home, err := resolveHome(opts)
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{home}, parts...)...), nil
}

// normalize validates options. When requireToken is false the token may be
// empty (display paths use a placeholder instead).
func normalize(opts Options, requireToken bool) (Options, error) {
	root := strings.TrimRight(strings.TrimSpace(opts.GatewayRoot), "/")
	if root == "" {
		return Options{}, fmt.Errorf("%w: empty gateway root", ErrInvalidOptions)
	}
	u, err := url.Parse(root)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Options{}, fmt.Errorf("%w: gateway root must be an absolute http(s) URL", ErrInvalidOptions)
	}
	if strings.HasSuffix(root, "/v1") {
		return Options{}, fmt.Errorf("%w: gateway root must not end with /v1", ErrInvalidOptions)
	}
	if requireToken && strings.TrimSpace(opts.Token) == "" {
		return Options{}, fmt.Errorf("%w: empty token", ErrInvalidOptions)
	}
	if strings.TrimSpace(opts.Model) == "" {
		opts.Model = DefaultModel
	}
	opts.GatewayRoot = root
	opts.Model = strings.TrimSpace(opts.Model)
	return opts, nil
}

// Inspect reports one tool's setup state without reading or returning any credential.
func Inspect(tool Tool, opts Options) (Status, error) {
	opts, err := normalize(opts, false)
	if err != nil {
		return Status{}, err
	}
	strategy := strategyFor(tool)
	st := Status{
		Tool:          tool,
		Strategy:      strategy,
		Writable:      isWritable(tool),
		Language:      languageFor(tool),
		ConfigSnippet: displaySnippet(tool, opts),
	}

	if strategy == StrategyGuided {
		home, err := resolveHome(opts)
		if err != nil {
			return Status{}, err
		}
		parts := guidedAppRelPath(tool)
		if len(parts) > 0 {
			if info, statErr := os.Stat(filepath.Join(append([]string{home}, parts...)...)); statErr == nil && info.IsDir() {
				st.Exists = true
			}
		}
		return st, nil
	}

	path, err := resolvePath(tool, opts)
	if err != nil {
		return Status{}, err
	}
	st.ConfigPath = path
	st.BackupPath = path + backupSuffix
	if tool == ToolCodex {
		st.EnvSnippet = fmt.Sprintf("export %s=%q", CodexEnvKey, PlaceholderToken)
	}
	if tool == ToolCopilot {
		st.EnvSnippet = copilotCLIEnv(opts.GatewayRoot, PlaceholderToken, opts.Model)
	}
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		st.Exists = true
	}

	meta, err := readMeta(path)
	if err != nil {
		if errors.Is(err, ErrBackupMissing) {
			return st, nil
		}
		return st, err
	}
	st.Connected = true
	current, readErr := os.ReadFile(path)
	if readErr != nil {
		st.Drifted = true
		return st, nil
	}
	st.Drifted = hashBytes(current) != meta.ConnectedHash
	return st, nil
}

// InspectAll inspects every supported tool.
func InspectAll(opts Options) ([]Status, error) {
	out := make([]Status, 0, len(Tools()))
	for _, tool := range Tools() {
		st, err := Inspect(tool, opts)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

// Apply writes the tool configuration (creating the file when missing) and
// stores a backup so Revert can restore the original state. Guided tools are
// rejected with ErrGuidedOnly.
func Apply(tool Tool, opts Options) (Status, error) {
	if !isWritable(tool) {
		return Status{}, fmt.Errorf("%w: %s", ErrGuidedOnly, tool)
	}
	opts, err := normalize(opts, true)
	if err != nil {
		return Status{}, err
	}
	path, err := resolvePath(tool, opts)
	if err != nil {
		return Status{}, err
	}

	original, err := os.ReadFile(path)
	exists := true
	if err != nil {
		if !os.IsNotExist(err) {
			return Status{}, err
		}
		exists = false
		original = nil
	}

	updated, err := render(tool, original, opts)
	if err != nil {
		return Status{}, err
	}

	meta, metaErr := readMeta(path)
	alreadyConnected := false
	switch {
	case metaErr == nil:
		alreadyConnected = true
		if exists && hashBytes(original) != meta.ConnectedHash {
			return Status{}, fmt.Errorf("%w: %s", ErrConcurrentModification, path)
		}
	case errors.Is(metaErr, ErrBackupMissing):
		meta = backupMeta{
			Tool:         tool,
			ConfigPath:   path,
			Existed:      exists,
			GatewayRoot:  opts.GatewayRoot,
			OriginalHash: hashBytes(original),
			OriginalMode: uint32(modeOf(path, exists)),
		}
	default:
		return Status{}, metaErr
	}

	meta.GatewayRoot = opts.GatewayRoot
	meta.ConnectedHash = hashBytes(updated)

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Status{}, fmt.Errorf("toolsetup: create config dir: %w", err)
	}
	// Never overwrite the original backup on re-apply: Revert must restore the
	// very first content we saw, not the previously connected one.
	if exists && !alreadyConnected {
		if err := os.WriteFile(path+backupSuffix, original, 0o600); err != nil {
			return Status{}, fmt.Errorf("toolsetup: write backup: %w", err)
		}
	}
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return Status{}, err
	}
	if err := os.WriteFile(path+backupSuffix+metaSuffix, metaBytes, 0o600); err != nil {
		return Status{}, fmt.Errorf("toolsetup: write backup metadata: %w", err)
	}
	if err := os.WriteFile(path, updated, 0o600); err != nil {
		return Status{}, fmt.Errorf("toolsetup: write config: %w", err)
	}
	// os.WriteFile keeps the mode of an existing file; secrets must be 0600.
	if err := os.Chmod(path, 0o600); err != nil {
		return Status{}, fmt.Errorf("toolsetup: tighten config permissions: %w", err)
	}
	return Inspect(tool, opts)
}

// Revert restores the state captured by Apply. It refuses to run when the file
// changed after Apply.
func Revert(tool Tool, opts Options) error {
	if !isWritable(tool) {
		return fmt.Errorf("%w: %s", ErrGuidedOnly, tool)
	}
	opts, err := normalize(opts, false)
	if err != nil {
		return err
	}
	path, err := resolvePath(tool, opts)
	if err != nil {
		return err
	}

	meta, err := readMeta(path)
	if err != nil {
		return err
	}

	current, readErr := os.ReadFile(path)
	if readErr != nil && !os.IsNotExist(readErr) {
		return readErr
	}
	if readErr == nil && hashBytes(current) != meta.ConnectedHash {
		return fmt.Errorf("%w: %s", ErrConcurrentModification, path)
	}

	if !meta.Existed {
		if readErr == nil {
			if err := os.Remove(path); err != nil {
				return fmt.Errorf("toolsetup: remove created config: %w", err)
			}
		}
		return clearBackup(path)
	}

	backup, err := os.ReadFile(path + backupSuffix)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: %s", ErrBackupMissing, path+backupSuffix)
		}
		return err
	}
	if hashBytes(backup) != meta.OriginalHash {
		return ErrBackupCorrupted
	}
	perm := os.FileMode(meta.OriginalMode).Perm()
	if perm == 0 {
		perm = 0o600
	}
	if err := os.WriteFile(path, backup, perm); err != nil {
		return fmt.Errorf("toolsetup: restore config: %w", err)
	}
	if err := os.Chmod(path, perm); err != nil {
		return fmt.Errorf("toolsetup: restore config permissions: %w", err)
	}
	return clearBackup(path)
}

// RevertResult reports the outcome for one tool in a RevertAll run.
type RevertResult struct {
	Tool       Tool   `json:"tool"`
	ConfigPath string `json:"configPath"`
	Reverted   bool   `json:"reverted"`
	Skipped    bool   `json:"skipped"`
	Error      string `json:"error,omitempty"`
}

// RevertAll restores every writable tool that Apply previously connected, in
// display order. A tool that is not connected is skipped. A tool whose file
// drifted after Apply (or whose backup is unreadable) is reported with its
// error and does not stop the others, so the operator sees exactly which
// files were restored and which were left untouched.
func RevertAll(opts Options) ([]RevertResult, error) {
	opts, err := normalize(opts, false)
	if err != nil {
		return nil, err
	}
	results := make([]RevertResult, 0, len(Tools()))
	for _, tool := range Tools() {
		if !isWritable(tool) {
			continue
		}
		res := RevertResult{Tool: tool}
		if path, pathErr := resolvePath(tool, opts); pathErr == nil {
			res.ConfigPath = path
		}
		st, inspectErr := Inspect(tool, opts)
		if inspectErr != nil {
			res.Error = inspectErr.Error()
			results = append(results, res)
			continue
		}
		if !st.Connected {
			res.Skipped = true
			results = append(results, res)
			continue
		}
		if revertErr := Revert(tool, opts); revertErr != nil {
			res.Error = revertErr.Error()
		} else {
			res.Reverted = true
		}
		results = append(results, res)
	}
	return results, nil
}

// Snippet returns the display form of a tool snippet (token replaced by a
// placeholder). It is safe to send to the rendering layer.
func Snippet(tool Tool, opts Options) (string, error) {
	opts, err := normalize(opts, false)
	if err != nil {
		return "", err
	}
	if _, err := toolStrategy(tool); err != nil {
		return "", err
	}
	return displaySnippet(tool, opts), nil
}

// SnippetWithToken returns the copy-ready snippet including the real token.
func SnippetWithToken(tool Tool, opts Options) (string, error) {
	opts, err := normalize(opts, true)
	if err != nil {
		return "", err
	}
	if _, err := toolStrategy(tool); err != nil {
		return "", err
	}
	return renderSnippet(tool, opts, opts.Token), nil
}

func toolStrategy(tool Tool) (Strategy, error) {
	for _, t := range Tools() {
		if t == tool {
			return strategyFor(tool), nil
		}
	}
	return "", fmt.Errorf("%w: %s", ErrUnsupportedTool, tool)
}

func displaySnippet(tool Tool, opts Options) string {
	return renderSnippet(tool, opts, PlaceholderToken)
}

func copilotCLIEnv(root, token, model string) string {
	return fmt.Sprintf(`export COPILOT_PROVIDER_TYPE=openai
export COPILOT_PROVIDER_BASE_URL=%s/v1
export COPILOT_PROVIDER_API_KEY=%q
export COPILOT_MODEL=%q
export COPILOT_PROVIDER_WIRE_API=completions`, root, token, model)
}

func renderSnippet(tool Tool, opts Options, token string) string {
	root := opts.GatewayRoot
	switch tool {
	case ToolClaudeCode:
		return fmt.Sprintf(`{
  "env": {
    "ANTHROPIC_BASE_URL": %q,
    "ANTHROPIC_AUTH_TOKEN": %q
  }
}`, root, token)
	case ToolCodex:
		return fmt.Sprintf(`model = %q
model_provider = "seasagi"

[model_providers.seasagi]
name = "SeasAGI"
base_url = %q
env_key = %q
wire_api = "chat"`, opts.Model, root+"/v1", CodexEnvKey)
	case ToolOpenCode:
		return fmt.Sprintf(`{
  "$schema": "https://opencode.ai/config.json",
  "provider": {
    "seasagi": {
      "npm": "@ai-sdk/openai-compatible",
      "name": "SeasAGI",
      "options": {
        "baseURL": %q,
        "apiKey": %q
      },
      "models": {
        %q: { "name": %q }
      }
    }
  }
}`, root+"/v1", token, opts.Model, opts.Model)
	case ToolCopilot:
		return fmt.Sprintf(`[{
  "name": "SeasAGI",
  "vendor": "customendpoint",
  "apiKey": %q,
  "apiType": "chat-completions",
  "models": [{
    "id": %q,
    "name": %q,
    "url": %q,
    "toolCalling": true,
    "vision": false,
    "maxInputTokens": 128000,
    "maxOutputTokens": 16000
  }]
}]`, token, opts.Model, opts.Model, root+"/v1/chat/completions")
	case ToolHermes:
		return fmt.Sprintf(`model:
  provider: "openai-api"
  default: %q
  base_url: %q
  api_mode: "chat_completions"
  api_key: %q`, opts.Model, root+"/v1", token)
	case ToolOpenClaw:
		return fmt.Sprintf(`{
  "models": {
    "providers": {
      "seasagi": {
        "baseUrl": %q,
        "apiKey": %q,
        "api": "openai-completions",
        "models": [{ "id": %q, "name": %q }]
      }
    }
  },
  "agents": {
    "defaults": {
      "model": { "primary": %q }
    }
  }
}`, root+"/v1", token, opts.Model, opts.Model, "seasagi/"+opts.Model)
	case ToolWorkBuddy:
		return fmt.Sprintf(`{
  "models": [{
    "id": %q,
    "name": %q,
    "vendor": "local",
    "provider": "openai",
    "url": %q,
    "apiKey": %q,
    "supportsToolCall": true,
    "maxInputTokens": 128000,
    "maxOutputTokens": 16000
  }]
}`, "seasagi-"+opts.Model, "SeasAGI · "+opts.Model, root+"/v1/chat/completions", token)
	case ToolCursor, ToolTrae, ToolCline, ToolQoder:
		return fmt.Sprintf(`{
  "Base URL": %q,
  "API Key": %q,
  "Model": %q
}`, root+"/v1", token, opts.Model)
	case ToolFreebuff:
		// Freebuff CLI configures providers interactively via /byok; we only reproduce the exact values to paste.
		return fmt.Sprintf(`# Freebuff CLI · /byok 接入 SeasAGI
freebuff
/byok
provider: openai-compatible
base-url: %s/v1
api-key: %s
model: %s

# 或在启动前导出环境变量
export OPENAI_BASE_URL=%s/v1
export OPENAI_API_KEY=%s`, root, token, opts.Model, root, token)
	default:
		return ""
	}
}

// render merges the SeasAGI fields into the existing config content.
func render(tool Tool, original []byte, opts Options) ([]byte, error) {
	switch tool {
	case ToolClaudeCode:
		return renderClaude(original, opts)
	case ToolOpenCode:
		return renderOpenCode(original, opts)
	case ToolCodex:
		return renderCodex(original, opts)
	case ToolCopilot:
		return renderCopilot(original, opts)
	case ToolHermes:
		return renderHermes(original, opts)
	case ToolOpenClaw:
		return renderOpenClaw(original, opts)
	case ToolWorkBuddy:
		return renderWorkBuddy(original, opts)
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedTool, tool)
	}
}

func renderClaude(original []byte, opts Options) ([]byte, error) {
	doc, err := decodeObject(original)
	if err != nil {
		return nil, err
	}
	env, err := childObject(doc, "env")
	if err != nil {
		return nil, err
	}
	env["ANTHROPIC_BASE_URL"] = opts.GatewayRoot
	env["ANTHROPIC_AUTH_TOKEN"] = opts.Token
	doc["env"] = env
	return encodeJSON(doc)
}

func renderOpenCode(original []byte, opts Options) ([]byte, error) {
	doc, err := decodeObject(original)
	if err != nil {
		return nil, err
	}
	if _, ok := doc["$schema"]; !ok {
		doc["$schema"] = "https://opencode.ai/config.json"
	}
	providers, err := childObject(doc, "provider")
	if err != nil {
		return nil, err
	}
	providers["seasagi"] = map[string]any{
		"npm":  "@ai-sdk/openai-compatible",
		"name": "SeasAGI",
		"options": map[string]any{
			"baseURL": opts.GatewayRoot + "/v1",
			"apiKey":  opts.Token,
		},
		"models": map[string]any{
			opts.Model: map[string]any{"name": opts.Model},
		},
	}
	doc["provider"] = providers
	return encodeJSON(doc)
}

func renderCodex(original []byte, opts Options) ([]byte, error) {
	stripped, _ := stripManagedBlock(string(original))
	for _, line := range strings.Split(stripped, "\n") {
		switch topLevelKey(line) {
		case "model", "model_provider":
			return nil, fmt.Errorf("%w: top-level model/model_provider already present", ErrConflictingConfig)
		}
	}

	body := strings.TrimRight(stripped, "\n")
	if body != "" {
		body += "\n\n"
	}
	body += fmt.Sprintf(`%s
model = %q
model_provider = "seasagi"

[model_providers.seasagi]
name = "SeasAGI"
base_url = %q
env_key = %q
wire_api = "chat"
%s
`, blockStart, opts.Model, opts.GatewayRoot+"/v1", CodexEnvKey, blockEnd)
	return []byte(body), nil
}

func renderCopilot(original []byte, opts Options) ([]byte, error) {
	var groups []map[string]any
	trimmed := bytes.TrimSpace(original)
	if len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &groups); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
		}
	}
	entry := map[string]any{
		"name":    "SeasAGI",
		"vendor":  "customendpoint",
		"apiKey":  opts.Token,
		"apiType": "chat-completions",
		"models": []any{map[string]any{
			"id":              opts.Model,
			"name":            opts.Model,
			"url":             opts.GatewayRoot + "/v1/chat/completions",
			"toolCalling":     true,
			"vision":          false,
			"maxInputTokens":  128000,
			"maxOutputTokens": 16000,
		}},
	}
	replaced := false
	for i, group := range groups {
		if name, _ := group["name"].(string); name == "SeasAGI" {
			groups[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		groups = append(groups, entry)
	}
	return encodeJSON(groups)
}

// renderHermes writes a YAML managed block. A pre-existing top-level `model:`
// mapping is replaced only when it is a simple key/value map; anything more
// complex is rejected instead of risking a broken YAML file.
func renderHermes(original []byte, opts Options) ([]byte, error) {
	content, _ := stripManagedBlock(string(original))
	lines := strings.Split(content, "\n")
	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == "model:" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			start = i
			break
		}
	}
	if start >= 0 {
		end := start + 1
		for end < len(lines) {
			line := lines[end]
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				end++
				continue
			}
			if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
				break
			}
			// Only simple "  key: value" pairs are safe to replace.
			if strings.HasPrefix(trimmed, "-") || leadingSpaces(line) > 2 {
				return nil, fmt.Errorf("%w: existing model block is not a simple mapping", ErrConflictingConfig)
			}
			end++
		}
		lines = append(lines[:start], lines[end:]...)
	}

	body := strings.TrimRight(strings.Join(lines, "\n"), "\n")
	if body != "" {
		body += "\n\n"
	}
	body += fmt.Sprintf(`%s
model:
  provider: "openai-api"
  default: %q
  base_url: %q
  api_mode: "chat_completions"
  api_key: %q
%s
`, blockStart, opts.Model, opts.GatewayRoot+"/v1", opts.Token, blockEnd)
	return []byte(body), nil
}

func renderOpenClaw(original []byte, opts Options) ([]byte, error) {
	doc, err := decodeObject(original)
	if err != nil {
		return nil, err
	}
	models, err := childObject(doc, "models")
	if err != nil {
		return nil, err
	}
	providers, err := childObject(models, "providers")
	if err != nil {
		return nil, err
	}
	providers["seasagi"] = map[string]any{
		"baseUrl": opts.GatewayRoot + "/v1",
		"apiKey":  opts.Token,
		"api":     "openai-completions",
		"models":  []any{map[string]any{"id": opts.Model, "name": opts.Model}},
	}
	models["providers"] = providers
	doc["models"] = models

	agents, err := childObject(doc, "agents")
	if err != nil {
		return nil, err
	}
	defaults, err := childObject(agents, "defaults")
	if err != nil {
		return nil, err
	}
	modelCfg, err := childObject(defaults, "model")
	if err != nil {
		return nil, err
	}
	if primary, _ := modelCfg["primary"].(string); primary == "" || strings.HasPrefix(primary, "seasagi/") {
		modelCfg["primary"] = "seasagi/" + opts.Model
	}
	defaults["model"] = modelCfg
	agents["defaults"] = defaults
	doc["agents"] = agents
	return encodeJSON(doc)
}

func renderWorkBuddy(original []byte, opts Options) ([]byte, error) {
	doc, err := decodeObject(original)
	if err != nil {
		return nil, err
	}
	var models []any
	if raw, ok := doc["models"]; ok {
		list, ok := raw.([]any)
		if !ok {
			return nil, fmt.Errorf("%w: models is not an array", ErrInvalidConfig)
		}
		models = list
	}
	id := "seasagi-" + opts.Model
	entry := map[string]any{
		"id":               id,
		"name":             "SeasAGI · " + opts.Model,
		"vendor":           "local",
		"provider":         "openai",
		"url":              opts.GatewayRoot + "/v1/chat/completions",
		"apiKey":           opts.Token,
		"supportsToolCall": true,
		"maxInputTokens":   128000,
		"maxOutputTokens":  16000,
	}
	replaced := false
	for i, item := range models {
		if m, ok := item.(map[string]any); ok {
			if existing, _ := m["id"].(string); existing == id {
				models[i] = entry
				replaced = true
				break
			}
		}
	}
	if !replaced {
		models = append(models, entry)
	}
	doc["models"] = models
	return encodeJSON(doc)
}

func stripManagedBlock(content string) (string, bool) {
	if content == "" {
		return "", false
	}
	var kept []string
	inBlock := false
	found := false
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == blockStart {
			inBlock = true
			found = true
			continue
		}
		if inBlock {
			if trimmed == blockEnd {
				inBlock = false
			}
			continue
		}
		kept = append(kept, line)
	}
	if !found {
		return content, false
	}
	return strings.Join(kept, "\n"), true
}

func topLevelKey(line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "[") {
		return ""
	}
	idx := strings.Index(trimmed, "=")
	if idx < 0 {
		return ""
	}
	return strings.Trim(strings.TrimSpace(trimmed[:idx]), `"'`)
}

func leadingSpaces(line string) int {
	n := 0
	for _, r := range line {
		if r != ' ' {
			break
		}
		n++
	}
	return n
}

func decodeObject(data []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if doc == nil {
		doc = map[string]any{}
	}
	return doc, nil
}

func childObject(doc map[string]any, key string) (map[string]any, error) {
	raw, ok := doc[key]
	if !ok {
		return map[string]any{}, nil
	}
	child, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: field %q is not an object", ErrInvalidConfig, key)
	}
	return child, nil
}

func encodeJSON(doc any) ([]byte, error) {
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func readMeta(path string) (backupMeta, error) {
	data, err := os.ReadFile(path + backupSuffix + metaSuffix)
	if err != nil {
		if os.IsNotExist(err) {
			return backupMeta{}, fmt.Errorf("%w: %s", ErrBackupMissing, path+backupSuffix+metaSuffix)
		}
		return backupMeta{}, err
	}
	var meta backupMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return backupMeta{}, fmt.Errorf("%w: %v", ErrBackupMissing, err)
	}
	return meta, nil
}

func clearBackup(path string) error {
	if err := os.Remove(path + backupSuffix); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Remove(path + backupSuffix + metaSuffix); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func modeOf(path string, exists bool) os.FileMode {
	if !exists {
		return 0
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Mode().Perm()
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
