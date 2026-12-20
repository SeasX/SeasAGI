package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/keychain"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
)

// Public extracts the externally visible fields from a full channel (all credentials are dropped).
func (ch Channel) Public() ChannelPublic {
	// Prefer the persisted explicit mode; when legacy config lacks the field, infer from credential presence.
	authType := ch.AuthType
	if authType == "" {
		switch {
		case ch.OAuthRefreshToken != "" || ch.OAuthTokenURL != "":
			authType = "oauth"
		case ch.APIKey != "" || len(ch.APIKeys) > 0:
			authType = "api_key"
		default:
			authType = "none"
		}
	}
	return ChannelPublic{
		ChannelID:              ch.ChannelID,
		ChannelType:            ch.ChannelType,
		ProviderType:           ch.ProviderType,
		DisplayName:            ch.DisplayName,
		BaseURL:                ch.BaseURL,
		Enabled:                ch.Enabled,
		HealthStatus:           ch.HealthStatus,
		Source:                 ch.Source,
		ProviderSpecificConfig: ch.ProviderSpecificConfig,
		SupportedModalities:    ch.SupportedModalities,
		Models:                 ch.Models,
		RetryConfig:            ch.RetryConfig,
		Weight:                 ch.Weight,
		Priority:               ch.Priority,
		MaxConcurrent:          ch.MaxConcurrent,
		OAuthClientID:          ch.OAuthClientID,
		OAuthTokenURL:          ch.OAuthTokenURL,
		AuthType:               authType,
	}
}

// toChannel converts the whitelist DTO back to a Channel (credential fields are zero-valued), used by list APIs that keep the []Channel API compatibility.
func (p ChannelPublic) toChannel() Channel {
	return Channel{
		ChannelID:              p.ChannelID,
		ChannelType:            p.ChannelType,
		ProviderType:           p.ProviderType,
		DisplayName:            p.DisplayName,
		BaseURL:                p.BaseURL,
		Enabled:                p.Enabled,
		HealthStatus:           p.HealthStatus,
		Source:                 p.Source,
		ProviderSpecificConfig: p.ProviderSpecificConfig,
		SupportedModalities:    p.SupportedModalities,
		Models:                 p.Models,
		RetryConfig:            p.RetryConfig,
		Weight:                 p.Weight,
		Priority:               p.Priority,
		MaxConcurrent:          p.MaxConcurrent,
		OAuthClientID:          p.OAuthClientID,
		OAuthTokenURL:          p.OAuthTokenURL,
		AuthType:               p.AuthType,
	}
}

// keychainCredentialStore's delegation calls are extracted into package-level function variables: the defaults still point to the real keychain implementation,
// so production behavior is unchanged; tests can temporarily swap in an in-memory fake to cover the wrapper methods without touching the real system keychain.
var (
	keychainSaveChannelKey  = keychain.SaveChannelKey
	keychainGetChannelKey   = keychain.GetChannelKey
	keychainSaveChannelKeys = keychain.SaveChannelKeys
	keychainGetChannelKeys  = keychain.GetChannelKeys
	keychainSaveSecret      = keychain.SaveSecret
	keychainGetSecret       = keychain.GetSecret
)

func (keychainCredentialStore) SaveChannelKey(channelID, apiKey string) error {
	return keychainSaveChannelKey(channelID, apiKey)
}

func (keychainCredentialStore) GetChannelKey(channelID string) (string, error) {
	return keychainGetChannelKey(channelID)
}

func (keychainCredentialStore) SaveChannelKeys(channelID string, apiKeys []string) error {
	return keychainSaveChannelKeys(channelID, apiKeys)
}

func (keychainCredentialStore) GetChannelKeys(channelID string) ([]string, error) {
	return keychainGetChannelKeys(channelID)
}

func (keychainCredentialStore) SaveSecret(name, value string) error {
	return keychainSaveSecret(name, value)
}

func (keychainCredentialStore) GetSecret(name string) (string, error) {
	return keychainGetSecret(name)
}

// ListChannelsPublic returns the whitelist DTO list for frontend display and config export (contains no credentials).
func (s *Service) ListChannelsPublic() ([]ChannelPublic, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]ChannelPublic, 0, len(s.channels))
	for _, ch := range s.channels {
		result = append(result, ch.Public())
	}
	return result, nil
}

// ListChannels keeps the original []Channel API compatibility; all credential fields are removed by the whitelist (CL-S1).
func (s *Service) ListChannels() ([]Channel, error) {
	public, err := s.ListChannelsPublic()
	if err != nil {
		return nil, err
	}
	result := make([]Channel, 0, len(public))
	for _, pub := range public {
		result = append(result, pub.toChannel())
	}
	return result, nil
}

// ListChannelsWithCredentials returns a copy of channels with real credentials, for controlled in-process use only
// (health checks, asset export). Credentials are taken from the in-memory copy first, and read from the keychain when missing;
// they are never exposed directly to the frontend.
func (s *Service) ListChannelsWithCredentials() ([]Channel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.listChannelsWithCredentialsLocked(), nil
}

func (s *Service) listChannelsWithCredentialsLocked() []Channel {
	store := s.credentialStore()
	result := make([]Channel, 0, len(s.channels))
	for _, ch := range s.channels {
		resolved := ch
		if resolved.APIKey == "" {
			if v, err := store.GetChannelKey(ch.ChannelID); err == nil {
				resolved.APIKey = v
			}
		}
		if len(resolved.APIKeys) == 0 {
			if keys, err := store.GetChannelKeys(ch.ChannelID); err == nil && len(keys) > 0 {
				resolved.APIKeys = keys
			}
		}
		if resolved.OAuthRefreshToken == "" && !isAPIKeyAuth(ch) {
			if v, err := store.GetSecret(oauthRefreshKeyName(ch.ChannelID)); err == nil {
				resolved.OAuthRefreshToken = v
			}
		}
		if resolved.OAuthClientSecret == "" && !isAPIKeyAuth(ch) {
			if v, err := store.GetSecret(oauthClientSecretKeyName(ch.ChannelID)); err == nil {
				resolved.OAuthClientSecret = v
			}
		}
		result = append(result, resolved)
	}
	return result
}

// NormalizeChannelWeights validates and normalizes Weight and MaxConcurrent for
// all channels. Weight defaults to 1 when <= 0; negative values are rejected.
// MaxConcurrent stays 0 (unlimited) unless explicitly set positive.
// Returns a slice of warning strings for channels that were auto-fixed.
func (s *Service) NormalizeChannelWeights() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	var warnings []string
	for i := range s.channels {
		if s.channels[i].Weight < 0 {
			warnings = append(warnings, fmt.Sprintf("channel %s: negative weight %d → 1", s.channels[i].ChannelID, s.channels[i].Weight))
			s.channels[i].Weight = 1
		} else if s.channels[i].Weight == 0 {
			s.channels[i].Weight = 1
		}
		if s.channels[i].MaxConcurrent < 0 {
			warnings = append(warnings, fmt.Sprintf("channel %s: negative max_concurrent %d → 0 (unlimited)", s.channels[i].ChannelID, s.channels[i].MaxConcurrent))
			s.channels[i].MaxConcurrent = 0
		}
	}
	if len(warnings) > 0 {
		_ = s.saveLocked()
	}
	return warnings
}

// ValidateChannelWeights checks whether all channels in a group have valid
// weights for WRR. Returns an error if any weight is negative.
func (s *Service) ValidateChannelWeights() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, ch := range s.channels {
		if ch.Weight < 0 {
			return fmt.Errorf("channel %s has negative weight %d", ch.ChannelID, ch.Weight)
		}
	}
	return nil
}

func (s *Service) SaveCustomChannel(ch Channel) (string, error) {
	// The channel address is used in outbound requests carrying the API Key; validate it before persisting to avoid SSRF/plaintext transmission.
	if err := validateChannelBaseURL(ch.BaseURL); err != nil {
		return "", err
	}
	// Strip trailing slashes uniformly, so the same endpoint is not judged as two channels due to a "/" difference, and so //v1 is not produced by concatenation.
	ch.BaseURL = strings.TrimRight(strings.TrimSpace(ch.BaseURL), "/")
	s.mu.Lock()
	defer s.mu.Unlock()

	ch.ChannelType = "custom"
	isNew := ch.ChannelID == ""
	if ch.ChannelID == "" {
		ch.ChannelID = generateChannelID()
	}
	if ch.HealthStatus == "" {
		ch.HealthStatus = "unknown"
	}
	if ch.ProviderSpecificConfig == nil {
		ch.ProviderSpecificConfig = map[string]string{}
	}
	// Normalize weight: default to 1 when unset
	if ch.Weight <= 0 {
		ch.Weight = 1
	}
	// Normalize max_concurrent: 0 means unlimited
	if ch.MaxConcurrent < 0 {
		ch.MaxConcurrent = 0
	}

	for i := range s.channels {
		if s.channels[i].ChannelID == ch.ChannelID {
			existingModels := s.channels[i].Models
			if len(ch.Models) == 0 {
				ch.Models = existingModels
			}
			// The frontend receives the sanitized channel (without the plaintext key). When the input carries no key, keep the existing
			// key in memory so that editing only other fields doesn't clear the credentials.
			if ch.APIKey == "" {
				ch.APIKey = s.channels[i].APIKey
			}
			if len(ch.APIKeys) == 0 {
				ch.APIKeys = s.channels[i].APIKeys
			}
			// Same for subscription-account credentials: the frontend never receives the refresh token / client secret, so editing other fields must not clear them (P2-6).
			// Explicitly switching to api_key mode is the opposite: keeping them would be treated as "still using a subscription account", so they must be cleared.
			if !isAPIKeyAuth(ch) {
				if ch.OAuthRefreshToken == "" {
					ch.OAuthRefreshToken = s.channels[i].OAuthRefreshToken
				}
				if ch.OAuthClientSecret == "" {
					ch.OAuthClientSecret = s.channels[i].OAuthClientSecret
				}
				if ch.OAuthClientID == "" {
					ch.OAuthClientID = s.channels[i].OAuthClientID
				}
				if ch.OAuthTokenURL == "" {
					ch.OAuthTokenURL = s.channels[i].OAuthTokenURL
				}
			}
			normalizeChannelAuth(&ch)
			if err := validateSubscriptionChannel(ch); err != nil {
				return "", err
			}
			s.channels[i] = ch
			return ch.ChannelID, s.saveLocked()
		}
	}

	// Duplicate import of a free channel: the same provider_type + base_url is treated as the same channel,
	// reusing the existing channel and merging models (re-importing after the platform updates the model list takes effect) rather than creating a duplicate channel.
	if isNew {
		for i := range s.channels {
			existing := &s.channels[i]
			if existing.ChannelType != "custom" {
				continue
			}
			if !strings.EqualFold(existing.ProviderType, ch.ProviderType) {
				continue
			}
			if !strings.EqualFold(strings.TrimRight(existing.BaseURL, "/"), ch.BaseURL) {
				continue
			}
			merged := existing.Models
			for _, m := range ch.Models {
				if !containsString(merged, m) {
					merged = append(merged, m)
				}
			}
			existing.Models = merged
			if len(ch.ProviderSpecificConfig) > 0 {
				if existing.ProviderSpecificConfig == nil {
					existing.ProviderSpecificConfig = map[string]string{}
				}
				for k, v := range ch.ProviderSpecificConfig {
					existing.ProviderSpecificConfig[k] = v
				}
			}
			return existing.ChannelID, s.saveLocked()
		}
	}

	normalizeChannelAuth(&ch)
	if err := validateSubscriptionChannel(ch); err != nil {
		return "", err
	}
	s.channels = append(s.channels, ch)
	return ch.ChannelID, s.saveLocked()
}

// isAPIKeyAuth reports whether the caller explicitly switched the channel to API Key mode (P2-6).
func isAPIKeyAuth(ch Channel) bool {
	return strings.EqualFold(strings.TrimSpace(ch.AuthType), "api_key")
}

// normalizeChannelAuth keeps AuthType consistent with the actual credentials: having OAuth credentials means oauth;
// explicit api_key mode clears any leftover OAuth credentials, avoiding two credential sets coexisting.
func normalizeChannelAuth(ch *Channel) {
	ch.AuthType = strings.ToLower(strings.TrimSpace(ch.AuthType))
	if ch.AuthType == "api_key" {
		ch.OAuthRefreshToken = ""
		ch.OAuthClientSecret = ""
		ch.OAuthClientID = ""
		ch.OAuthTokenURL = ""
		return
	}
	if ch.OAuthRefreshToken != "" && ch.OAuthTokenURL != "" {
		ch.AuthType = "oauth"
		return
	}
	if ch.AuthType == "oauth" {
		return // Left to validateSubscriptionChannel, which reports "incomplete subscription account config"
	}
	if ch.APIKey != "" || len(ch.APIKeys) > 0 {
		ch.AuthType = "api_key"
	}
}

// validateSubscriptionChannel validates whether the subscription account (OAuth/refresh_token) config is complete as a pair (P2-6).
// Configuring only the token endpoint without a refresh token (or vice versa) would fail inevitably at outbound time, so it is rejected at save time.
func validateSubscriptionChannel(ch Channel) error {
	hasToken := strings.TrimSpace(ch.OAuthRefreshToken) != ""
	hasURL := strings.TrimSpace(ch.OAuthTokenURL) != ""
	if hasToken != hasURL || (strings.EqualFold(ch.AuthType, "oauth") && !hasToken) {
		return fmt.Errorf("channel %s: 订阅型账户需同时配置 oauth_token_url 与 oauth_refresh_token", ch.ChannelID)
	}
	if hasURL {
		if err := validateChannelBaseURL(ch.OAuthTokenURL); err != nil {
			return fmt.Errorf("channel %s oauth_token_url: %w", ch.ChannelID, err)
		}
	}
	return nil
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func (s *Service) DeleteCustomChannel(channelID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	filtered := s.channels[:0]
	for _, ch := range s.channels {
		if ch.ChannelID != channelID {
			filtered = append(filtered, ch)
		}
	}
	s.channels = filtered
	if s.config.DefaultChannelID == channelID {
		s.config.DefaultChannelID = ""
	}
	// Also clear the channel credentials from the system secure storage to avoid leaving usable orphaned keys.
	_ = keychain.DeleteChannelKey(channelID)
	_ = keychain.DeleteChannelKeys(channelID)
	_ = keychain.DeleteSecret(oauthRefreshKeyName(channelID))
	_ = keychain.DeleteSecret(oauthClientSecretKeyName(channelID))
	return s.saveLocked()
}

func (s *Service) ReorderChannels(orderedIDs []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	idIndex := make(map[string]int, len(orderedIDs))
	for i, id := range orderedIDs {
		idIndex[id] = i
	}

	sorted := make([]Channel, 0, len(s.channels))
	unsorted := make([]Channel, 0)

	for _, ch := range s.channels {
		if _, ok := idIndex[ch.ChannelID]; ok {
			unsorted = append(unsorted, ch)
		} else {
			sorted = append(sorted, ch)
		}
	}

	for i := 0; i < len(unsorted)-1; i++ {
		for j := i + 1; j < len(unsorted); j++ {
			if idIndex[unsorted[i].ChannelID] > idIndex[unsorted[j].ChannelID] {
				unsorted[i], unsorted[j] = unsorted[j], unsorted[i]
			}
		}
	}

	s.channels = append(unsorted, sorted...)
	return s.saveLocked()
}

func (s *Service) UpdateChannelHealth(channelID, health string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.channels {
		if s.channels[i].ChannelID == channelID {
			s.channels[i].HealthStatus = health
			return s.saveLocked()
		}
	}
	return nil
}

func (s *Service) UpsertPlatformChannels(channels []Channel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Channels issued by the platform also carry credentials outbound; validate BaseURL for each (skip empty values).
	for _, ch := range channels {
		if err := validateChannelBaseURL(ch.BaseURL); err != nil {
			return fmt.Errorf("platform channel %s: %w", ch.ChannelID, err)
		}
	}

	// R2-D3 (2026-12-19, Neeke ruling): a platform channel the user
	// disabled locally stays disabled across syncs. The server payload
	// decides membership and metadata; the on/off switch is the user's.
	localEnabled := make(map[string]bool)
	customChannels := make([]Channel, 0, len(s.channels))
	for _, ch := range s.channels {
		if ch.ChannelType != "platform" {
			customChannels = append(customChannels, ch)
			continue
		}
		localEnabled[ch.ChannelID] = ch.Enabled
	}

	for _, ch := range channels {
		ch.ChannelType = "platform"
		if ch.HealthStatus == "" {
			ch.HealthStatus = "healthy"
		}
		if enabled, seen := localEnabled[ch.ChannelID]; seen {
			ch.Enabled = enabled
		}
		customChannels = append(customChannels, ch)
	}
	s.channels = customChannels
	return s.saveLocked()
}

// SetPlatformChannelEnabled flips the Enabled flag of a stored platform
// channel (R2-D3). Platform channels are server-owned, so this is the
// one local mutation allowed on them; UpsertPlatformChannels preserves
// it across syncs.
func (s *Service) SetPlatformChannelEnabled(channelID string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.channels {
		if s.channels[i].ChannelID == channelID && s.channels[i].ChannelType == "platform" {
			s.channels[i].Enabled = enabled
			return s.saveLocked()
		}
	}
	return fmt.Errorf("platform channel %s not found", channelID)
}

func (s *Service) ClearPlatformChannels() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	filtered := s.channels[:0]
	for _, ch := range s.channels {
		if ch.ChannelType != "platform" {
			filtered = append(filtered, ch)
		}
	}
	s.channels = filtered
	if s.config.DefaultChannelID != "" {
		found := false
		for _, ch := range s.channels {
			if ch.ChannelID == s.config.DefaultChannelID {
				found = true
				break
			}
		}
		if !found {
			s.config.DefaultChannelID = ""
		}
	}
	return s.saveLocked()
}

func (s *Service) GetChannel(channelID string) (Channel, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, ch := range s.channels {
		if ch.ChannelID == channelID {
			return ch, true
		}
	}
	return Channel{}, false
}

func (s *Service) FirstEnabledChannel(channelType string) (Channel, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, ch := range s.channels {
		if ch.Enabled && (channelType == "" || ch.ChannelType == channelType) {
			return ch, true
		}
	}
	return Channel{}, false
}

func (s *Service) ResolvePreferredChannel() (Channel, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.config.DefaultChannelID != "" {
		for _, ch := range s.channels {
			if ch.ChannelID == s.config.DefaultChannelID && ch.Enabled {
				return ch, true
			}
		}
	}

	for _, ch := range s.channels {
		if ch.ChannelType == "custom" && ch.Enabled {
			return ch, true
		}
	}
	for _, ch := range s.channels {
		if ch.Enabled {
			return ch, true
		}
	}
	return Channel{}, false
}

func (s *Service) ResolveChannelsForModel(model string) ([]Channel, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	normalizedModel := strings.TrimSpace(model)
	if normalizedModel == "" {
		normalizedModel = strings.TrimSpace(s.config.DefaultModel)
	}

	exact := make([]Channel, 0)
	generic := make([]Channel, 0)
	var preferred *Channel

	for _, ch := range s.channels {
		if !ch.Enabled {
			continue
		}

		if s.config.DefaultChannelID != "" && ch.ChannelID == s.config.DefaultChannelID {
			copyChannel := ch
			preferred = &copyChannel
		}

		if supportsModel(ch, normalizedModel) {
			exact = append(exact, ch)
			continue
		}
		if normalizedModel != "" && len(ch.Models) == 0 {
			generic = append(generic, ch)
		}
	}

	ordered := make([]Channel, 0, len(exact)+len(generic))
	if preferred != nil && preferred.Enabled {
		if supportsModel(*preferred, normalizedModel) || (normalizedModel != "" && len(preferred.Models) == 0) {
			ordered = append(ordered, *preferred)
		}
	}

	appendUnique := func(items []Channel) {
		for _, candidate := range items {
			exists := false
			for _, current := range ordered {
				if current.ChannelID == candidate.ChannelID {
					exists = true
					break
				}
			}
			if !exists {
				ordered = append(ordered, candidate)
			}
		}
	}

	appendUnique(exact)
	appendUnique(generic)

	if len(ordered) == 0 && normalizedModel == "" {
		for _, ch := range s.channels {
			if ch.Enabled {
				ordered = append(ordered, ch)
			}
		}
	}

	return ordered, normalizedModel
}

func (s *Service) UpdateChannelModels(channelID string, models []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.channels {
		if s.channels[i].ChannelID == channelID {
			s.channels[i].Models = append([]string(nil), models...)
			if len(models) > 0 {
				s.channels[i].HealthStatus = "healthy"
			}
			return s.saveLocked()
		}
	}
	return nil
}

// restoreChannelSecretsLocked restores channel keys into memory. config.json no longer persists plaintext credentials;
// single/multiple API Keys and OAuth tokens are all stored in the keychain; it also handles leftover plaintext in old configs (migrating it into the keychain).
// A failed migration write only logs a warning and does not clear in-memory credentials; a later save retries it.
// The caller must hold s.mu.
func (s *Service) restoreChannelSecretsLocked() {
	store := s.credentialStore()
	if s.savedSecretSig == nil {
		s.savedSecretSig = make(map[string]string)
	}
	for i := range s.channels {
		ch := &s.channels[i]
		migrationFailed := false
		if len(ch.APIKeys) > 0 {
			if err := store.SaveChannelKeys(ch.ChannelID, ch.APIKeys); err != nil {
				migrationFailed = true
				logging.Warningf("config: migrate channel keys for %s failed: %v", ch.ChannelID, err)
			}
		} else if keys, err := store.GetChannelKeys(ch.ChannelID); err == nil && len(keys) > 0 {
			ch.APIKeys = keys
		}

		// Old channels that configured only a single key must also be migrated into secure storage: otherwise the signature already contains that key,
		// so a later saveLocked skips writing due to an identical signature, leaving the keychain without a value after the plaintext is cleared.
		if ch.APIKey != "" {
			if err := store.SaveChannelKey(ch.ChannelID, ch.APIKey); err != nil {
				migrationFailed = true
				logging.Warningf("config: migrate channel key for %s failed: %v", ch.ChannelID, err)
			}
		}

		// OAuth refresh tokens and client secrets are also sensitive credentials; migrate them into the system secure storage.
		// Explicit api_key mode no longer restores old subscription credentials (P2-6).
		if !isAPIKeyAuth(*ch) {
			if token := strings.TrimSpace(ch.OAuthRefreshToken); token != "" {
				if err := store.SaveSecret(oauthRefreshKeyName(ch.ChannelID), token); err != nil {
					migrationFailed = true
					logging.Warningf("config: migrate oauth refresh token for %s failed: %v", ch.ChannelID, err)
				}
			} else if token, err := store.GetSecret(oauthRefreshKeyName(ch.ChannelID)); err == nil {
				ch.OAuthRefreshToken = token
			}
			if secret := strings.TrimSpace(ch.OAuthClientSecret); secret != "" {
				if err := store.SaveSecret(oauthClientSecretKeyName(ch.ChannelID), secret); err != nil {
					migrationFailed = true
					logging.Warningf("config: migrate oauth client secret for %s failed: %v", ch.ChannelID, err)
				}
			} else if secret, err := store.GetSecret(oauthClientSecretKeyName(ch.ChannelID)); err == nil {
				ch.OAuthClientSecret = secret
			}
		}
		// Record the currently persisted signature to avoid repeated keychain writes in later saveLocked calls; do not record it when migration fails,
		// so the next saveLocked keeps retrying.
		if !migrationFailed {
			s.savedSecretSig[ch.ChannelID] = secretSignature(*ch)
		}
	}
}

func oauthRefreshKeyName(channelID string) string { return "oauth_refresh_" + channelID }

func oauthClientSecretKeyName(channelID string) string { return "oauth_client_secret_" + channelID }

// secretSignature is a content fingerprint of channel credentials, used to skip keychain writes when unchanged.
func secretSignature(ch Channel) string {
	return strings.Join(ch.APIKeys, "\x00") + "\x01" + ch.APIKey + "\x01" +
		ch.OAuthRefreshToken + "\x01" + ch.OAuthClientSecret
}

// persistChannelSecretsLocked writes channel credentials to secure storage. Any write failure returns an error,
// which the caller handles fail-closed (don't persist, don't clear memory, keep a copy for retry).
func (s *Service) persistChannelSecretsLocked(store credentialStore, ch Channel) error {
	if len(ch.APIKeys) > 0 {
		if err := store.SaveChannelKeys(ch.ChannelID, ch.APIKeys); err != nil {
			return err
		}
		// The first key is also written to the single-key slot for compatibility with code paths that read only a single key.
		if ch.APIKey == "" && ch.APIKeys[0] != "" {
			if err := store.SaveChannelKey(ch.ChannelID, ch.APIKeys[0]); err != nil {
				return err
			}
		}
	}
	if ch.APIKey != "" {
		if err := store.SaveChannelKey(ch.ChannelID, ch.APIKey); err != nil {
			return err
		}
	}
	if ch.OAuthRefreshToken != "" {
		if err := store.SaveSecret(oauthRefreshKeyName(ch.ChannelID), ch.OAuthRefreshToken); err != nil {
			return err
		}
	}
	if ch.OAuthClientSecret != "" {
		if err := store.SaveSecret(oauthClientSecretKeyName(ch.ChannelID), ch.OAuthClientSecret); err != nil {
			return err
		}
	}
	return nil
}

// rememberPendingSecretsLocked keeps a copy of credentials whose write failed, to retry on the next save.
func (s *Service) rememberPendingSecretsLocked(ch Channel) {
	if s.pendingSecrets == nil {
		s.pendingSecrets = make(map[string]pendingChannelSecrets)
	}
	s.pendingSecrets[ch.ChannelID] = pendingChannelSecrets{
		apiKey:            ch.APIKey,
		apiKeys:           append([]string(nil), ch.APIKeys...),
		oauthRefreshToken: ch.OAuthRefreshToken,
		oauthClientSecret: ch.OAuthClientSecret,
	}
}

// flushPendingSecretsLocked retries previously failed keychain writes; returns an error if they still fail.
func (s *Service) flushPendingSecretsLocked(store credentialStore) error {
	for channelID, pending := range s.pendingSecrets {
		ch := Channel{
			ChannelID:         channelID,
			APIKey:            pending.apiKey,
			APIKeys:           pending.apiKeys,
			OAuthRefreshToken: pending.oauthRefreshToken,
			OAuthClientSecret: pending.oauthClientSecret,
		}
		if err := s.persistChannelSecretsLocked(store, ch); err != nil {
			return err
		}
		delete(s.pendingSecrets, channelID)
	}
	return nil
}

// Sanitize returns a channel copy with all credential fields removed (single/multiple API Keys, OAuth refresh token,
// client secret and other sensitive fields are all zeroed). Any external output must be built through it (CL-S1).
func (ch Channel) Sanitize() Channel {
	return ch.Public().toChannel()
}

func sanitizeChannel(ch Channel) Channel {
	// Credentials are never exposed: sensitive fields are all zeroed when rebuilding via the whitelist DTO (CL-S1).
	return ch.Sanitize()
}

func generateChannelID() string {
	replacer := strings.NewReplacer(" ", "-", "_", "-")
	return "ch_" + replacer.Replace(strings.ToLower(time.Now().Format("20060102150405.000000")))
}

func supportsModel(ch Channel, model string) bool {
	if model == "" {
		return true
	}
	for _, candidate := range ch.Models {
		if candidate == model {
			return true
		}
	}
	return false
}

func normalizeModels(models []string) []string {
	result := make([]string, 0, len(models))
	seen := map[string]struct{}{}
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		if _, ok := seen[model]; ok {
			continue
		}
		seen[model] = struct{}{}
		result = append(result, model)
	}
	return result
}
