package config

import (
	"fmt"
	"testing"
)

// toggleCredentialStore simulates secure storage in memory and can fail write operations on demand, used to cover failure/migration branches.
type toggleCredentialStore struct {
	single  map[string]string
	multi   map[string][]string
	secrets map[string]string

	failSaveChannelKey  bool
	failSaveChannelKeys bool
	failSaveSecret      bool
}

func newToggleCredentialStore() *toggleCredentialStore {
	return &toggleCredentialStore{
		single:  make(map[string]string),
		multi:   make(map[string][]string),
		secrets: make(map[string]string),
	}
}

func (s *toggleCredentialStore) SaveChannelKey(channelID, apiKey string) error {
	if s.failSaveChannelKey {
		return fmt.Errorf("save channel key failed")
	}
	s.single[channelID] = apiKey
	return nil
}

func (s *toggleCredentialStore) GetChannelKey(channelID string) (string, error) {
	if v, ok := s.single[channelID]; ok {
		return v, nil
	}
	return "", fmt.Errorf("key not found: %s", channelID)
}

func (s *toggleCredentialStore) SaveChannelKeys(channelID string, apiKeys []string) error {
	if s.failSaveChannelKeys {
		return fmt.Errorf("save channel keys failed")
	}
	s.multi[channelID] = append([]string(nil), apiKeys...)
	return nil
}

func (s *toggleCredentialStore) GetChannelKeys(channelID string) ([]string, error) {
	if v, ok := s.multi[channelID]; ok {
		return v, nil
	}
	return nil, fmt.Errorf("keys not found: %s", channelID)
}

func (s *toggleCredentialStore) SaveSecret(name, value string) error {
	if s.failSaveSecret {
		return fmt.Errorf("save secret failed")
	}
	s.secrets[name] = value
	return nil
}

func (s *toggleCredentialStore) GetSecret(name string) (string, error) {
	if v, ok := s.secrets[name]; ok {
		return v, nil
	}
	return "", fmt.Errorf("secret not found: %s", name)
}

// TestKeychainCredentialStoreDelegates covers keychainCredentialStore's wrapper methods:
// injects an in-memory implementation by replacing package-level function variables, avoiding touching the real system keychain.
func TestKeychainCredentialStoreDelegates(t *testing.T) {
	origSaveChannelKey := keychainSaveChannelKey
	origGetChannelKey := keychainGetChannelKey
	origSaveChannelKeys := keychainSaveChannelKeys
	origGetChannelKeys := keychainGetChannelKeys
	origSaveSecret := keychainSaveSecret
	origGetSecret := keychainGetSecret
	t.Cleanup(func() {
		keychainSaveChannelKey = origSaveChannelKey
		keychainGetChannelKey = origGetChannelKey
		keychainSaveChannelKeys = origSaveChannelKeys
		keychainGetChannelKeys = origGetChannelKeys
		keychainSaveSecret = origSaveSecret
		keychainGetSecret = origGetSecret
	})

	store := newToggleCredentialStore()
	keychainSaveChannelKey = store.SaveChannelKey
	keychainGetChannelKey = store.GetChannelKey
	keychainSaveChannelKeys = store.SaveChannelKeys
	keychainGetChannelKeys = store.GetChannelKeys
	keychainSaveSecret = store.SaveSecret
	keychainGetSecret = store.GetSecret

	var cs credentialStore = keychainCredentialStore{}
	if err := cs.SaveChannelKey("ch1", "sk-1"); err != nil {
		t.Fatalf("SaveChannelKey: %v", err)
	}
	if got, err := cs.GetChannelKey("ch1"); err != nil || got != "sk-1" {
		t.Fatalf("GetChannelKey = %q, %v", got, err)
	}
	if err := cs.SaveChannelKeys("ch1", []string{"a", "b"}); err != nil {
		t.Fatalf("SaveChannelKeys: %v", err)
	}
	if got, err := cs.GetChannelKeys("ch1"); err != nil || len(got) != 2 {
		t.Fatalf("GetChannelKeys = %v, %v", got, err)
	}
	if err := cs.SaveSecret("s1", "v1"); err != nil {
		t.Fatalf("SaveSecret: %v", err)
	}
	if got, err := cs.GetSecret("s1"); err != nil || got != "v1" {
		t.Fatalf("GetSecret = %q, %v", got, err)
	}
}

// TestChannelPublicAuthType covers the three auth-type inferences of Public().
func TestChannelPublicAuthType(t *testing.T) {
	cases := []struct {
		name string
		ch   Channel
		want string
	}{
		{"oauth_refresh", Channel{OAuthRefreshToken: "rt"}, "oauth"},
		{"oauth_token_url", Channel{OAuthTokenURL: "https://oauth"}, "oauth"},
		{"api_key", Channel{APIKey: "sk"}, "api_key"},
		{"api_keys", Channel{APIKeys: []string{"sk"}}, "api_key"},
		{"none", Channel{}, "none"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.ch.Public().AuthType; got != tc.want {
				t.Fatalf("AuthType = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestSanitizeAndSanitizeChannelRemovesCredentials covers Sanitize / sanitizeChannel.
func TestSanitizeAndSanitizeChannelRemovesCredentials(t *testing.T) {
	ch := Channel{
		ChannelID:         "ch_cred",
		DisplayName:       "keep",
		APIKey:            "sk-plain",
		APIKeys:           []string{"sk-a", "sk-b"},
		OAuthRefreshToken: "refresh",
		OAuthClientSecret: "secret",
	}
	for name, got := range map[string]Channel{
		"Sanitize":        ch.Sanitize(),
		"sanitizeChannel": sanitizeChannel(ch),
	} {
		if got.APIKey != "" || len(got.APIKeys) != 0 || got.OAuthRefreshToken != "" || got.OAuthClientSecret != "" {
			t.Fatalf("%s 未清除凭证: %+v", name, got)
		}
		if got.DisplayName != "keep" || got.ChannelID != "ch_cred" {
			t.Fatalf("%s 误删展示字段: %+v", name, got)
		}
	}
}

// TestNormalizeAndValidateChannelWeights covers weight normalization and validation.
func TestNormalizeAndValidateChannelWeights(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	svc.channels = []Channel{
		{ChannelID: "neg", Weight: -3, MaxConcurrent: -2},
		{ChannelID: "zero", Weight: 0, MaxConcurrent: 5},
		{ChannelID: "ok", Weight: 4, MaxConcurrent: 0},
	}

	if err := svc.ValidateChannelWeights(); err == nil {
		t.Fatal("存在负权重时应返回错误")
	}

	warnings := svc.NormalizeChannelWeights()
	if len(warnings) != 2 {
		t.Fatalf("warnings = %d, want 2: %v", len(warnings), warnings)
	}
	for _, ch := range svc.channels {
		if ch.Weight <= 0 {
			t.Fatalf("channel %s weight 未归一化: %d", ch.ChannelID, ch.Weight)
		}
		if ch.MaxConcurrent < 0 {
			t.Fatalf("channel %s max_concurrent 未归一化: %d", ch.ChannelID, ch.MaxConcurrent)
		}
	}
	if err := svc.ValidateChannelWeights(); err != nil {
		t.Fatalf("归一化后不应再报错: %v", err)
	}
}

// TestRememberPendingSecretsLocked covers recording an in-memory copy of pending retry credentials.
func TestRememberPendingSecretsLocked(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	svc.pendingSecrets = nil // trigger the initialization branch

	svc.rememberPendingSecretsLocked(Channel{
		ChannelID:         "ch_pending",
		APIKey:            "sk",
		APIKeys:           []string{"a", "b"},
		OAuthRefreshToken: "rt",
		OAuthClientSecret: "cs",
	})
	pending, ok := svc.pendingSecrets["ch_pending"]
	if !ok {
		t.Fatal("pendingSecrets 未记录")
	}
	if pending.apiKey != "sk" || len(pending.apiKeys) != 2 || pending.oauthRefreshToken != "rt" || pending.oauthClientSecret != "cs" {
		t.Fatalf("pending 内容不符: %+v", pending)
	}
}

// TestPersistChannelSecretsLockedBranches covers the success/failure branches of writing each credential field.
func TestPersistChannelSecretsLockedBranches(t *testing.T) {
	t.Run("success_all_fields", func(t *testing.T) {
		svc := newCoverageService(t, AppConfig{})
		store := newToggleCredentialStore()
		ch := Channel{
			ChannelID:         "ch_all",
			APIKeys:           []string{"first", "second"},
			OAuthRefreshToken: "rt",
			OAuthClientSecret: "cs",
		}
		// When APIKey is empty, the first of multiple keys should also be written to the single-key slot.
		if err := svc.persistChannelSecretsLocked(store, ch); err != nil {
			t.Fatalf("persist: %v", err)
		}
		if store.single["ch_all"] != "first" {
			t.Fatalf("单 key 槽位 = %q, want first", store.single["ch_all"])
		}
		if store.secrets[oauthRefreshKeyName("ch_all")] != "rt" ||
			store.secrets[oauthClientSecretKeyName("ch_all")] != "cs" {
			t.Fatalf("OAuth secret 未写入: %+v", store.secrets)
		}

		// Explicit APIKey branch.
		store2 := newToggleCredentialStore()
		if err := svc.persistChannelSecretsLocked(store2, Channel{ChannelID: "ch_single", APIKey: "explicit"}); err != nil {
			t.Fatalf("persist explicit: %v", err)
		}
		if store2.single["ch_single"] != "explicit" {
			t.Fatalf("显式 APIKey 未写入: %q", store2.single["ch_single"])
		}
	})

	failingStore := func(configure func(*toggleCredentialStore)) *toggleCredentialStore {
		s := newToggleCredentialStore()
		configure(s)
		return s
	}
	failCases := []struct {
		name  string
		store *toggleCredentialStore
		ch    Channel
	}{
		{"fail_multi_keys", failingStore(func(s *toggleCredentialStore) { s.failSaveChannelKeys = true }), Channel{ChannelID: "c1", APIKeys: []string{"a"}}},
		{"fail_single_after_multi", failingStore(func(s *toggleCredentialStore) { s.failSaveChannelKey = true }), Channel{ChannelID: "c2", APIKeys: []string{"a"}}},
		{"fail_single_key", failingStore(func(s *toggleCredentialStore) { s.failSaveChannelKey = true }), Channel{ChannelID: "c3", APIKey: "sk"}},
		{"fail_refresh", failingStore(func(s *toggleCredentialStore) { s.failSaveSecret = true }), Channel{ChannelID: "c4", OAuthRefreshToken: "rt"}},
		{"fail_client_secret", failingStore(func(s *toggleCredentialStore) { s.failSaveSecret = true }), Channel{ChannelID: "c5", OAuthClientSecret: "cs"}},
	}
	for _, tc := range failCases {
		t.Run(tc.name, func(t *testing.T) {
			svc := newCoverageService(t, AppConfig{})
			if err := svc.persistChannelSecretsLocked(tc.store, tc.ch); err == nil {
				t.Fatal("写入失败时应返回错误")
			}
		})
	}
}

// TestFlushPendingSecretsLocked covers the success and failure of flushing pending retry credentials.
func TestFlushPendingSecretsLocked(t *testing.T) {
	t.Run("success_clears_pending", func(t *testing.T) {
		svc := newCoverageService(t, AppConfig{})
		store := newToggleCredentialStore()
		svc.pendingSecrets["ch_ok"] = pendingChannelSecrets{apiKey: "sk"}
		if err := svc.flushPendingSecretsLocked(store); err != nil {
			t.Fatalf("flush: %v", err)
		}
		if len(svc.pendingSecrets) != 0 {
			t.Fatal("成功刷新后应清空 pending")
		}
	})

	t.Run("failure_keeps_pending", func(t *testing.T) {
		svc := newCoverageService(t, AppConfig{})
		store := newToggleCredentialStore()
		store.failSaveChannelKey = true
		svc.pendingSecrets["ch_fail"] = pendingChannelSecrets{apiKey: "sk"}
		if err := svc.flushPendingSecretsLocked(store); err == nil {
			t.Fatal("刷新失败时应返回错误")
		}
		if len(svc.pendingSecrets) != 1 {
			t.Fatal("刷新失败时应保留 pending")
		}
	})
}

// TestRestoreChannelSecretsLockedSuccess covers the branches of migrating from memory and backfilling from storage.
func TestRestoreChannelSecretsLockedSuccess(t *testing.T) {
	store := newToggleCredentialStore()
	// Pre-place a channel with empty credentials to verify backfilling from storage.
	store.multi["ch_read"] = []string{"k1", "k2"}
	store.secrets[oauthRefreshKeyName("ch_read")] = "rt-read"
	store.secrets[oauthClientSecretKeyName("ch_read")] = "cs-read"

	svc := newCoverageService(t, AppConfig{})
	svc.secrets = store
	svc.channels = []Channel{
		{
			ChannelID:         "ch_migrate",
			APIKeys:           []string{"a", "b"},
			APIKey:            "single",
			OAuthRefreshToken: "rt",
			OAuthClientSecret: "cs",
		},
		{ChannelID: "ch_read"},
	}

	svc.restoreChannelSecretsLocked()

	if store.multi["ch_migrate"][0] != "a" || store.single["ch_migrate"] != "single" {
		t.Fatalf("迁移写入不符: single=%q multi=%v", store.single["ch_migrate"], store.multi["ch_migrate"])
	}
	if svc.channels[1].APIKeys[0] != "k1" ||
		svc.channels[1].OAuthRefreshToken != "rt-read" ||
		svc.channels[1].OAuthClientSecret != "cs-read" {
		t.Fatalf("存储回填失败: %+v", svc.channels[1])
	}
	// Both channels migrated successfully, so a signature should be recorded.
	if _, ok := svc.savedSecretSig["ch_migrate"]; !ok {
		t.Fatal("迁移成功应记录签名")
	}
	if _, ok := svc.savedSecretSig["ch_read"]; !ok {
		t.Fatal("回填后应记录签名")
	}
}

// TestRestoreChannelSecretsLockedMigrationFailure covers keeping in-memory credentials without recording a signature when the migration write fails.
func TestRestoreChannelSecretsLockedMigrationFailure(t *testing.T) {
	store := newToggleCredentialStore()
	store.failSaveChannelKey = true
	store.failSaveChannelKeys = true
	store.failSaveSecret = true

	svc := newCoverageService(t, AppConfig{})
	svc.secrets = store
	svc.channels = []Channel{{
		ChannelID:         "ch_fail",
		APIKeys:           []string{"a"},
		APIKey:            "single",
		OAuthRefreshToken: "rt",
		OAuthClientSecret: "cs",
	}}

	svc.restoreChannelSecretsLocked()

	if _, ok := svc.savedSecretSig["ch_fail"]; ok {
		t.Fatal("迁移失败时不应记录签名")
	}
	if svc.channels[0].APIKey != "single" {
		t.Fatal("迁移失败时应保留内存凭证")
	}
}

// TestListChannelsWithCredentialsReadsStore covers the branch of backfilling multiple keys / OAuth from storage.
func TestListChannelsWithCredentialsReadsStore(t *testing.T) {
	store := newFakeCredentialStore()
	store.multi["ch_x"] = []string{"k1", "k2"}
	store.secrets[oauthRefreshKeyName("ch_x")] = "rt"
	store.secrets[oauthClientSecretKeyName("ch_x")] = "cs"
	store.single["ch_x"] = "single"

	svc := newCoverageService(t, AppConfig{})
	svc.secrets = store
	svc.channels = []Channel{{ChannelID: "ch_x"}}

	channels, err := svc.ListChannelsWithCredentials()
	if err != nil {
		t.Fatalf("ListChannelsWithCredentials: %v", err)
	}
	got := channels[0]
	if got.APIKey != "single" || len(got.APIKeys) != 2 || got.OAuthRefreshToken != "rt" || got.OAuthClientSecret != "cs" {
		t.Fatalf("凭证回填不符: %+v", got)
	}
}

// TestSaveCustomChannelNormalizesDefaults covers default-value normalization when creating a custom channel.
func TestSaveCustomChannelNormalizesDefaults(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	id, err := svc.SaveCustomChannel(Channel{
		DisplayName:   "normalize",
		BaseURL:       "https://normalize.example.com/",
		Weight:        0,
		MaxConcurrent: -5,
	})
	if err != nil {
		t.Fatalf("SaveCustomChannel: %v", err)
	}
	ch, ok := svc.GetChannel(id)
	if !ok {
		t.Fatal("channel not found")
	}
	if ch.ChannelType != "custom" {
		t.Errorf("ChannelType = %q, want custom", ch.ChannelType)
	}
	if ch.HealthStatus != "unknown" {
		t.Errorf("HealthStatus = %q, want unknown", ch.HealthStatus)
	}
	if ch.Weight != 1 {
		t.Errorf("Weight = %d, want 1", ch.Weight)
	}
	if ch.MaxConcurrent != 0 {
		t.Errorf("MaxConcurrent = %d, want 0", ch.MaxConcurrent)
	}
	if ch.ProviderSpecificConfig == nil {
		t.Error("ProviderSpecificConfig 不应为 nil")
	}
	if ch.BaseURL != "https://normalize.example.com" {
		t.Errorf("BaseURL = %q, want trailing slash trimmed", ch.BaseURL)
	}
}

// TestSaveCustomChannelEditKeepsCredentials covers keeping models and credentials when editing an existing channel.
func TestSaveCustomChannelEditKeepsCredentials(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	id, err := svc.SaveCustomChannel(Channel{
		DisplayName: "original",
		BaseURL:     "https://edit.example.com",
		Enabled:     true,
		Models:      []string{"gpt-4o"},
		APIKey:      "sk-keep",
		APIKeys:     []string{"sk-keep", "sk-second"},
	})
	if err != nil {
		t.Fatalf("first save: %v", err)
	}

	if _, err := svc.SaveCustomChannel(Channel{
		ChannelID:              id,
		DisplayName:            "edited",
		BaseURL:                "https://edit.example.com",
		ProviderSpecificConfig: map[string]string{"region": "us"},
	}); err != nil {
		t.Fatalf("edit save: %v", err)
	}

	ch, ok := svc.GetChannel(id)
	if !ok {
		t.Fatal("channel not found after edit")
	}
	if ch.DisplayName != "edited" {
		t.Errorf("DisplayName = %q, want edited", ch.DisplayName)
	}
	if len(ch.Models) != 1 || ch.Models[0] != "gpt-4o" {
		t.Errorf("编辑时未保留模型: %v", ch.Models)
	}
	if ch.APIKey != "sk-keep" || len(ch.APIKeys) != 2 {
		t.Errorf("编辑时未保留凭证: key=%q keys=%v", ch.APIKey, ch.APIKeys)
	}
	if ch.ProviderSpecificConfig["region"] != "us" {
		t.Errorf("ProviderSpecificConfig 未更新: %v", ch.ProviderSpecificConfig)
	}
}

// TestSaveCustomChannelDedupeMergesProviderConfig covers all branches of merging a duplicate import.
func TestSaveCustomChannelDedupeMergesProviderConfig(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	// Directly inject several existing channels to trigger the continue on ChannelType/ProviderType/BaseURL mismatch
	// and the branch that initializes nil config after a match.
	svc.channels = []Channel{
		{ChannelID: "p1", ChannelType: "platform", ProviderType: "groq", BaseURL: "https://api.groq.com/openai/v1"},
		{ChannelID: "c2", ChannelType: "custom", ProviderType: "other", BaseURL: "https://api.groq.com/openai/v1"},
		{ChannelID: "c3", ChannelType: "custom", ProviderType: "groq", BaseURL: "https://different.example.com"},
		{ChannelID: "c4", ChannelType: "custom", ProviderType: "groq", BaseURL: "https://api.groq.com/openai/v1", Models: []string{"m1"}},
	}

	gotID, err := svc.SaveCustomChannel(Channel{
		ProviderType:           "GROQ",
		BaseURL:                "https://api.groq.com/openai/v1/",
		Models:                 []string{"m1", "m2"},
		ProviderSpecificConfig: map[string]string{"region": "us"},
	})
	if err != nil {
		t.Fatalf("SaveCustomChannel: %v", err)
	}
	if gotID != "c4" {
		t.Fatalf("应复用 c4，got %q", gotID)
	}
	ch, _ := svc.GetChannel("c4")
	if len(ch.Models) != 2 {
		t.Fatalf("模型未合并去重: %v", ch.Models)
	}
	if ch.ProviderSpecificConfig["region"] != "us" {
		t.Fatalf("nil 配置未初始化并合并: %v", ch.ProviderSpecificConfig)
	}
}

// TestDeleteCustomChannelClearsDefault covers clearing the default channel on deletion.
func TestDeleteCustomChannelClearsDefault(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	id, _ := svc.SaveCustomChannel(Channel{DisplayName: "d", BaseURL: "https://d.example.com"})
	svc.config.DefaultChannelID = id
	if err := svc.DeleteCustomChannel(id); err != nil {
		t.Fatalf("DeleteCustomChannel: %v", err)
	}
	if svc.config.DefaultChannelID != "" {
		t.Fatalf("默认通道未清理: %q", svc.config.DefaultChannelID)
	}
}

// TestUpdateChannelHealthNotFound covers returning silently when updating a non-existent channel.
func TestUpdateChannelHealthNotFound(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	if err := svc.UpdateChannelHealth("missing", "healthy"); err != nil {
		t.Fatalf("不存在通道不应报错: %v", err)
	}
}

// TestUpsertPlatformChannelsKeepsCustom covers keeping custom channels when upserting platform channels.
func TestUpsertPlatformChannelsKeepsCustom(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	customID, err := svc.SaveCustomChannel(Channel{
		DisplayName: "custom",
		BaseURL:     "https://custom.example.com",
		Models:      []string{"gpt-4o"},
	})
	if err != nil {
		t.Fatalf("SaveCustomChannel: %v", err)
	}

	if err := svc.UpsertPlatformChannels([]Channel{{
		ChannelID: "plat-1",
		BaseURL:   "https://plat.example.com",
		Enabled:   true,
	}}); err != nil {
		t.Fatalf("UpsertPlatformChannels: %v", err)
	}

	if _, ok := svc.GetChannel(customID); !ok {
		t.Fatal("平台更新不应删除自定义通道")
	}
	plat, ok := svc.GetChannel("plat-1")
	if !ok {
		t.Fatal("平台通道未写入")
	}
	if plat.HealthStatus != "healthy" {
		t.Fatalf("平台通道健康状态默认值 = %q, want healthy", plat.HealthStatus)
	}
	if plat.ChannelType != "platform" {
		t.Fatalf("平台通道类型 = %q, want platform", plat.ChannelType)
	}
}

// TestClearPlatformChannelsDefaultChannel covers handling of the default channel when clearing platform channels.
func TestClearPlatformChannelsDefaultChannel(t *testing.T) {
	// The default channel is a platform channel -> it should be emptied after clearing.
	svc := newCoverageService(t, AppConfig{})
	svc.channels = []Channel{{ChannelID: "plat-1", ChannelType: "platform", Enabled: true}}
	svc.config.DefaultChannelID = "plat-1"
	if err := svc.ClearPlatformChannels(); err != nil {
		t.Fatalf("ClearPlatformChannels: %v", err)
	}
	if svc.config.DefaultChannelID != "" {
		t.Fatalf("指向平台通道的默认值应清空, got %q", svc.config.DefaultChannelID)
	}

	// The default channel is a custom channel -> it should be kept after clearing.
	svc2 := newCoverageService(t, AppConfig{})
	svc2.channels = []Channel{
		{ChannelID: "plat-2", ChannelType: "platform", Enabled: true},
		{ChannelID: "custom-1", ChannelType: "custom", Enabled: true},
	}
	svc2.config.DefaultChannelID = "custom-1"
	if err := svc2.ClearPlatformChannels(); err != nil {
		t.Fatalf("ClearPlatformChannels: %v", err)
	}
	if svc2.config.DefaultChannelID != "custom-1" {
		t.Fatalf("指向自定义通道的默认值应保留, got %q", svc2.config.DefaultChannelID)
	}
}

// TestResolvePreferredChannelFallbacks covers the two-level fallback for a non-default channel.
func TestResolvePreferredChannelFallbacks(t *testing.T) {
	// Only platform channels -> falls to the last "any enabled channel" branch.
	svc := newCoverageService(t, AppConfig{})
	svc.channels = []Channel{
		{ChannelID: "plat", ChannelType: "platform", Enabled: true},
	}
	ch, ok := svc.ResolvePreferredChannel()
	if !ok || ch.ChannelID != "plat" {
		t.Fatalf("应回退到启用通道, got %v %v", ch, ok)
	}

	// An enabled custom channel exists -> prefer custom.
	svc2 := newCoverageService(t, AppConfig{})
	svc2.channels = []Channel{
		{ChannelID: "plat", ChannelType: "platform", Enabled: true},
		{ChannelID: "custom", ChannelType: "custom", Enabled: true},
	}
	ch, ok = svc2.ResolvePreferredChannel()
	if !ok || ch.ChannelID != "custom" {
		t.Fatalf("应优先 custom, got %q", ch.ChannelID)
	}

	// The default channel is disabled -> fall back after bypassing the default branch.
	svc3 := newCoverageService(t, AppConfig{})
	svc3.channels = []Channel{
		{ChannelID: "default", ChannelType: "custom", Enabled: false},
		{ChannelID: "other", ChannelType: "platform", Enabled: true},
	}
	svc3.config.DefaultChannelID = "default"
	ch, ok = svc3.ResolvePreferredChannel()
	if !ok || ch.ChannelID != "other" {
		t.Fatalf("默认通道禁用时应回退, got %q", ch.ChannelID)
	}
}

// TestResolveChannelsForModelBranches covers the exact/generalized/preferred/empty-model fallback branches.
func TestResolveChannelsForModelBranches(t *testing.T) {
	// Empty model and no default model -> return all enabled channels.
	svc := newCoverageService(t, AppConfig{})
	svc.channels = []Channel{
		{ChannelID: "a", Enabled: true},
		{ChannelID: "b", Enabled: false},
		{ChannelID: "c", Enabled: true, Models: []string{"x"}},
	}
	ordered, model := svc.ResolveChannelsForModel("   ")
	if model != "" {
		t.Fatalf("resolved model = %q, want empty", model)
	}
	if len(ordered) != 2 {
		t.Fatalf("空模型应回退所有启用通道, got %d", len(ordered))
	}

	// Exact hit + generic channel with no models.
	svc2 := newCoverageService(t, AppConfig{})
	svc2.channels = []Channel{
		{ChannelID: "exact", Enabled: true, Models: []string{"gpt-4o"}},
		{ChannelID: "generic", Enabled: true},
		{ChannelID: "disabled", Enabled: false},
	}
	ordered, _ = svc2.ResolveChannelsForModel("gpt-4o")
	if len(ordered) != 2 || ordered[0].ChannelID != "exact" || ordered[1].ChannelID != "generic" {
		t.Fatalf("精确+泛化顺序不符: %+v", ordered)
	}

	// The preferred channel supports this model -> place it first.
	svc3 := newCoverageService(t, AppConfig{})
	svc3.channels = []Channel{
		{ChannelID: "a", Enabled: true, Models: []string{"gpt-4o"}},
		{ChannelID: "b", Enabled: true, Models: []string{"gpt-4o"}},
	}
	svc3.config.DefaultChannelID = "b"
	ordered, _ = svc3.ResolveChannelsForModel("gpt-4o")
	if len(ordered) != 2 || ordered[0].ChannelID != "b" {
		t.Fatalf("首选通道未置顶: %+v", ordered)
	}

	// The preferred channel has models but does not support this one -> do not pin it to the top.
	svc4 := newCoverageService(t, AppConfig{})
	svc4.channels = []Channel{
		{ChannelID: "a", Enabled: true, Models: []string{"gpt-4o"}},
		{ChannelID: "b", Enabled: true, Models: []string{"other"}},
	}
	svc4.config.DefaultChannelID = "b"
	ordered, _ = svc4.ResolveChannelsForModel("gpt-4o")
	if len(ordered) != 1 || ordered[0].ChannelID != "a" {
		t.Fatalf("不支持该模型的首选通道不应入选: %+v", ordered)
	}
}

// TestSupportsModelAndNormalizeModels covers the helper function branches.
func TestSupportsModelAndNormalizeModels(t *testing.T) {
	if !supportsModel(Channel{Models: []string{"m"}}, "") {
		t.Fatal("空模型应匹配任意通道")
	}
	if !supportsModel(Channel{Models: []string{"m"}}, "m") {
		t.Fatal("模型应命中")
	}
	if supportsModel(Channel{Models: []string{"m"}}, "other") {
		t.Fatal("不匹配的模型不应命中")
	}

	got := normalizeModels([]string{" a ", "", "a", "b"})
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("normalizeModels = %v", got)
	}
}
