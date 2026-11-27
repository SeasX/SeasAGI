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
	}
}

func (s *Service) ensureOptimizationConfig() {
	if s.config.Optimizations == nil {
		def := defaultOptimizationConfig()
		s.config.Optimizations = &def
		_ = s.saveLocked()
	}
}

func defaultSecurityConfig() SecurityConfig {
	return SecurityConfig{
		PIIMaskingEnabled:     false,
		PromptInjectionAction: PromptInjectionLog,
		ErrorSanitizeEnabled:  true,
	}
}

func (s *Service) ensureSecurityConfig() {
	if s.config.Security == nil {
		def := defaultSecurityConfig()
		s.config.Security = &def
		_ = s.saveLocked()
		return
	}
	if s.config.Security.PromptInjectionAction == "" {
		s.config.Security.PromptInjectionAction = PromptInjectionLog
		_ = s.saveLocked()
	}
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
		PlatformAPIBaseURL: "https://seasagi.seasx.ai/api/v1",
		// The RTK/Caveman defaults must match the frontend fallbacks (SettingsPage: rtk_enabled ?? true,
		// caveman_style ?? "concise"), otherwise on a fresh install the backend is off while the UI shows on,
		// so the first toggle click has no effect. Existing config files are overridden by load() and are unaffected.
		RTKEnabled:        true,
		RTKMaxOutputChars: 8000,
		CavemanStyle:      "concise",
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
