package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// IsMarketGrantChannelID reports whether a channel ID is a Token market Grant reference.
func IsMarketGrantChannelID(channelID string) bool {
	return strings.HasPrefix(channelID, MarketGrantChannelPrefix)
}

func NewService(cfg AppConfig) *Service {
	return NewServiceWithPath(cfg, defaultConfigPath())
}

// NewServiceWithPath is the same as NewService, but persists the config to the given path (for test isolation).
func NewServiceWithPath(cfg AppConfig, path string) *Service {
	svc := &Service{
		config:         cfg,
		channels:       []Channel{},
		path:           path,
		secrets:        keychainCredentialStore{},
		pendingSecrets: make(map[string]pendingChannelSecrets),
		savedSecretSig: make(map[string]string),
	}
	_ = svc.load()
	svc.ensureOptimizationConfig()
	svc.ensureSecurityConfig()
	svc.ensureBuiltinTemplates()
	svc.migrateModelCombos()
	return svc
}

func defaultOptimizationConfig() OptimizationConfig {
	return OptimizationConfig{
		Mode:               "value_first",
		PenaltyEnabled:     true,
		PenaltyDecaySec:    120,
		HealthCheckEnabled: true,
		HealthCheckSec:     300,
		HealthMaxFailures:  3,
		CooldownEnabled:    true,
		CooldownSec:        120,
		StickyEnabled:      true,
		StickyTTLSec:       1800,
		PresetEnabled:      true,
		DefaultPreset:      "budget",
		Scenarios:          defaultOptimizationScenarios(),
	}
}

// defaultOptimizationScenarios provides the factory configuration of "fixed combo + system prompt" for the five optimization scenarios:
// after the user selects a scenario, the prompt is injected into all requests globally; requests with no model/auto are routed to the bound combo.
func defaultOptimizationScenarios() []OptimizationScenario {
	return []OptimizationScenario{
		{
			TaskType:  "general_chat",
			ComboName: "gpt-4o-fallback",
			SystemPrompt: "你是一位严谨、友善的通用助手。回答要准确、结构清晰；不确定时明确说明，不要编造事实。" +
				"除非用户要求，否则不要输出与问题无关的内容。",
		},
		{
			TaskType:  "tool_calling",
			ComboName: "claude-sonnet-round-robin",
			SystemPrompt: "你是一个工具调用专家。优先通过提供的函数/工具获取事实，不要臆测工具结果。" +
				"需要多步操作时按顺序调用工具，并在最终回答中说明使用了哪些工具及关键结果。",
		},
		{
			TaskType:  "structured_output",
			ComboName: "fast-cheap-fallback",
			SystemPrompt: "你是一个严格的结构化输出引擎。只输出符合用户要求的 JSON（或指定格式），" +
				"不要输出 Markdown 代码块、前后缀说明或多余文字。字段缺失时使用 null，不要编造字段。",
		},
		{
			TaskType:  "long_context",
			ComboName: "claude-opus-4-8-fallback",
			SystemPrompt: "你擅长处理长上下文。回答前先在材料中定位关键信息，引用原文要点并注明来源位置；" +
				"材料未提及时明确说明“材料中未提及”，不要引入外部假设。",
		},
		{
			TaskType:  "vision",
			ComboName: "gpt-4o-fallback",
			SystemPrompt: "你是一个视觉理解助手。先客观描述图像中可见的元素、文字与布局，再结合问题给出结论；" +
				"无法从图像确认的内容要明确说明，不要编造细节。",
		},
	}
}

func (s *Service) ensureOptimizationConfig() {
	if s.config.Optimizations == nil {
		def := defaultOptimizationConfig()
		s.config.Optimizations = &def
		_ = s.saveLocked()
		return
	}
	// Fill in the default scenarios when an old config lacks the scenario field, preserving the user's configured mode and resilience parameters.
	changed := false
	if len(s.config.Optimizations.Scenarios) == 0 {
		s.config.Optimizations.Scenarios = defaultOptimizationScenarios()
		changed = true
	} else {
		existing := make(map[string]struct{}, len(s.config.Optimizations.Scenarios))
		for _, sc := range s.config.Optimizations.Scenarios {
			existing[NormalizeOptimizationTaskType(sc.TaskType)] = struct{}{}
		}
		for _, def := range defaultOptimizationScenarios() {
			if _, ok := existing[def.TaskType]; !ok {
				s.config.Optimizations.Scenarios = append(s.config.Optimizations.Scenarios, def)
				changed = true
			}
		}
	}
	if active := NormalizeOptimizationTaskType(s.config.Optimizations.ActiveScenario); active != s.config.Optimizations.ActiveScenario {
		s.config.Optimizations.ActiveScenario = active
		changed = true
	}
	if changed {
		_ = s.saveLocked()
	}
}

func defaultSecurityConfig() SecurityConfig {
	return SecurityConfig{
		PIIMaskingEnabled:           false,
		PromptInjectionAction:       PromptInjectionLog,
		ErrorSanitizeEnabled:        true,
		ModelGuardrailEnabled:       false,
		ModelGuardrailAction:        "block",
		ModelGuardrailThreshold:     0.7,
		ModelGuardrailOnUnavailable: "fail_closed",
		ModelGuardrailTimeoutMs:     3000,
	}
}

func (s *Service) ensureSecurityConfig() {
	if s.config.Security == nil {
		def := defaultSecurityConfig()
		s.config.Security = &def
		_ = s.saveLocked()
		return
	}
	changed := false
	if s.config.Security.PromptInjectionAction == "" {
		s.config.Security.PromptInjectionAction = PromptInjectionLog
		changed = true
	}
	sec := s.config.Security
	if sec.ModelGuardrailAction == "" {
		sec.ModelGuardrailAction = "block"
		changed = true
	}
	if sec.ModelGuardrailThreshold <= 0 || sec.ModelGuardrailThreshold > 1 {
		sec.ModelGuardrailThreshold = 0.7
		changed = true
	}
	if sec.ModelGuardrailOnUnavailable == "" {
		sec.ModelGuardrailOnUnavailable = "fail_closed"
		changed = true
	}
	if sec.ModelGuardrailTimeoutMs <= 0 {
		sec.ModelGuardrailTimeoutMs = 3000
		changed = true
	}
	if changed {
		_ = s.saveLocked()
	}
}

// defaultPlatformAPIBaseURL is the platform API address shipped with the
// current release.
const defaultPlatformAPIBaseURL = "https://SeasAGI.ai/api/v1"

// legacyPlatformAPIBaseURL is the platform API address shipped before the
// move to the seasagi.ai domain. That domain no longer serves, so a stored
// value equal to the old default would leave upgraded users pointing at a
// dead address forever. load() rewrites exactly that one value to the
// current default; any other stored value is a deliberate user setting and
// is left untouched.
const legacyPlatformAPIBaseURL = "https://seasagi.seasx.ai/api/v1"

// migrateLegacyPlatformAPIBaseURL rewrites the retired default platform API
// address in cfg to the current default. It reports whether it changed
// anything.
func migrateLegacyPlatformAPIBaseURL(cfg *AppConfig) bool {
	stored := strings.TrimRight(strings.TrimSpace(cfg.PlatformAPIBaseURL), "/")
	if !strings.EqualFold(stored, legacyPlatformAPIBaseURL) {
		return false
	}
	cfg.PlatformAPIBaseURL = defaultPlatformAPIBaseURL
	return true
}

func LoadOrDefault() (AppConfig, error) {
	svc := NewService(AppConfig{
		ListenPort:         4318,
		RoutingStrategy:    "fallback",
		StickyChannelUse:   2,
		AutoLaunch:         false,
		AutoUpdate:         true,
		LogRetentionDays:   30,
		AnalyticsEnabled:   false,
		PlatformAPIBaseURL: defaultPlatformAPIBaseURL,
		// The RTK/Caveman defaults must match the frontend fallbacks (SettingsPage: rtk_enabled ?? true,
		// caveman_style ?? "concise"), otherwise on a fresh install the backend is off while the UI shows on,
		// so the first toggle click has no effect. Existing config files are overridden by load() and are unaffected.
		RTKEnabled:        true,
		RTKMaxOutputChars: 8000,
		CavemanStyle:      "concise",
		// Context compaction stays off until the user enables it; budgets follow the Freebuff defaults.
		ContextCompactMaxTokens:  120000,
		ContextCompactUserTokens: 50000,
		ContextCompactToolTokens: 20000,
	})
	if err := svc.load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return svc.config, err
	}
	return svc.config, nil
}

func (s *Service) load() error {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}

	var state persistedState
	if err := json.Unmarshal(data, &state); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.config = state.Config
	s.channels = state.Channels
	s.moduleConfig = nil
	s.restoreChannelSecretsLocked()
	if migrateLegacyPlatformAPIBaseURL(&s.config) {
		// Persist the rewrite so the retired address does not come back on
		// the next start. Best effort, like the other load-time backfills:
		// the in-memory value is already fixed for this run.
		_ = s.saveLocked()
	}
	return nil
}

func (s *Service) saveLocked() error {
	// The config directory/files contain channel and token metadata and are restricted to the current user.
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}

	store := s.credentialStore()
	if s.savedSecretSig == nil {
		s.savedSecretSig = make(map[string]string)
	}
	// Retry previously failed credential writes first to avoid proceeding with unpersisted credentials.
	if err := s.flushPendingSecretsLocked(store); err != nil {
		return fmt.Errorf("retry pending keychain writes: %w", err)
	}

	channels := make([]Channel, 0, len(s.channels))
	for i := range s.channels {
		ch := s.channels[i]
		// Plaintext credentials are not persisted: single keys, multiple keys, and OAuth tokens are all stored in the keychain.
		// Write failures must be fail-closed: return an error, keep a copy for retry, and do not clear credentials from memory.
		if secretSignature(ch) != s.savedSecretSig[ch.ChannelID] {
			if err := s.persistChannelSecretsLocked(store, ch); err != nil {
				s.rememberPendingSecretsLocked(ch)
				return fmt.Errorf("persist channel %s credentials to keychain: %w", ch.ChannelID, err)
			}
			s.savedSecretSig[ch.ChannelID] = secretSignature(ch)
		}
		ch.APIKey = ""
		ch.APIKeys = nil
		ch.OAuthRefreshToken = ""
		ch.OAuthClientSecret = ""
		channels = append(channels, ch)
	}

	state := persistedState{
		Config:   s.config,
		Channels: channels,
	}

	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(s.path, data, 0o600); err != nil {
		return err
	}
	// The existing config file may have been written with 0644 by an older version, so tighten permissions explicitly.
	return os.Chmod(s.path, 0o600)
}

// writeFileAtomic writes a temp file in the same directory then renames it, to avoid leaving a half-written config on crash;
// both the temp file and the final file use the given perm.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

func defaultConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "seasagi-config.json"
	}
	return filepath.Join(home, "Library", "Application Support", "SeasAGI", "config.json")
}
