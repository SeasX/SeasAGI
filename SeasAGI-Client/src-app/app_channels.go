package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	neturl "net/url"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/discovery"
	"github.com/SeasAGI/SeasAGI-Client/internal/keychain"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
	"github.com/SeasAGI/SeasAGI-Client/internal/urlguard"
)

// SetPlatformChannelEnabled toggles a platform channel locally (R2-D3);
// the choice survives platform syncs.
func (a *App) SetPlatformChannelEnabled(channelID string, enabled bool) error {
	return a.configSvc.SetPlatformChannelEnabled(channelID, enabled)
}

func (a *App) SyncPlatformChannels() error {
	if !a.authSvc.IsLoggedIn() {
		return fmt.Errorf("not logged in")
	}
	platformChannels, err := a.authSvc.FetchPlatformChannels(a.ctx)
	if err != nil {
		return err
	}
	return a.configSvc.UpsertPlatformChannels(convertPlatformChannels(platformChannels))
}

// FreeChannelsResult is the free-channel fetch result: it distinguishes "not logged in / fetch failed / genuinely empty",
// so the frontend does not render all three cases as blank.
type FreeChannelsResult struct {
	LoggedIn bool             `json:"logged_in"`
	Channels []map[string]any `json:"channels"`
	Error    string           `json:"error,omitempty"`
}

// FetchFreeChannels pulls the free channel list from the enterprise server (preferred) or the platform API.
// Guests receive locked entries (no usable base_url) so the Token market can show what is available and prompt sign-in.
// region (e.g. "CN") is forwarded so the enterprise server can apply region/compliance policies (P2-4).
func (a *App) FetchFreeChannels(region string) FreeChannelsResult {
	loggedIn := a.authSvc.IsLoggedIn()
	seeds, err := a.authSvc.FetchFreeChannels(a.ctx, region)
	if err != nil {
		return FreeChannelsResult{LoggedIn: loggedIn, Channels: []map[string]any{}, Error: err.Error()}
	}
	if seeds == nil {
		seeds = []map[string]any{}
	}
	return FreeChannelsResult{LoggedIn: loggedIn, Channels: seeds}
}

// FetchEnterpriseChannels pulls the channel list from the enterprise server, including provider_type, base_url, and models.
// The client uses it to sync the channels configured on the enterprise server to the local side.
func (a *App) FetchEnterpriseChannels() []map[string]any {
	if !a.authSvc.IsLoggedIn() {
		return []map[string]any{}
	}
	channels, err := a.authSvc.FetchEnterpriseChannels(a.ctx)
	if err != nil {
		return []map[string]any{{"error": err.Error()}}
	}
	if channels == nil {
		return []map[string]any{}
	}
	return channels
}

// FetchModelCatalog pulls the model catalog from the enterprise server so the channel configuration page can auto-complete the model list by provider.
func (a *App) FetchModelCatalog() []map[string]any {
	if !a.authSvc.IsLoggedIn() {
		return []map[string]any{}
	}
	models, err := a.authSvc.FetchModelCatalog(a.ctx)
	if err != nil {
		return []map[string]any{{"error": err.Error()}}
	}
	if models == nil {
		return []map[string]any{}
	}
	return models
}

// FetchModelIndex pulls the AI model index ranking (public data, no login required; enterprise server preferred, falling back to the platform API).
// Returns {category, updated_at, entries:[...]}; returns {"error": ...} on failure.
func (a *App) FetchModelIndex(category string) map[string]any {
	data, err := a.authSvc.FetchModelIndex(a.ctx, category)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	if data == nil {
		return map[string]any{}
	}
	return data
}

func (a *App) ListChannels() ([]config.Channel, error) {
	return a.configSvc.ListChannels()
}

// TrackFunnelEvent records one content-free funnel event (free -> registered -> paid).
// Best effort: failures never reach the UI.
func (a *App) TrackFunnelEvent(event string, channelID int, source string) map[string]any {
	_ = a.authSvc.TrackFunnelEvent(a.ctx, event, channelID, source)
	return map[string]any{"ok": true}
}

// TrackSponsorEvent records one impression or click on a sponsored free channel (P2-2).
// Best effort: failures never reach the UI.
func (a *App) TrackSponsorEvent(providerID, kind string) map[string]any {
	_ = a.authSvc.ReportSponsorEvent(a.ctx, providerID, kind)
	return map[string]any{"ok": true}
}

// GetFreeChannelRewards returns the caller's invite code, streak and bonus breakdown (P2-1).
func (a *App) GetFreeChannelRewards() map[string]any {
	data, err := a.authSvc.GetFreeChannelRewards(a.ctx)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	return data
}

// RedeemInviteCode redeems an invite code and returns the granted bonus (P2-1).
func (a *App) RedeemInviteCode(code string) map[string]any {
	data, err := a.authSvc.RedeemInviteCode(a.ctx, code)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	return data
}

func (a *App) SaveCustomChannel(channel config.Channel) (string, error) {
	if channel.ChannelID == "" {
		channel.ChannelID = fmt.Sprintf("ch_%d", time.Now().UnixNano())
	}
	// Store the single key in the keychain
	if channel.APIKey != "" {
		if err := keychain.SaveChannelKey(channel.ChannelID, channel.APIKey); err != nil {
			return "", err
		}
	}
	// Store multiple keys in the keychain (never written to config.json). The first key is also written to the
	// single-key slot for compatibility with call paths that only read the single key.
	if len(channel.APIKeys) > 0 {
		if err := keychain.SaveChannelKeys(channel.ChannelID, channel.APIKeys); err != nil {
			return "", err
		}
		if channel.APIKey == "" && channel.APIKeys[0] != "" {
			if err := keychain.SaveChannelKey(channel.ChannelID, channel.APIKeys[0]); err != nil {
				return "", err
			}
		}
	}
	return a.configSvc.SaveCustomChannel(channel)
}

func (a *App) DeleteCustomChannel(channelID string) error {
	if err := keychain.DeleteChannelKey(channelID); err != nil {
		return err
	}
	if err := keychain.DeleteChannelKeys(channelID); err != nil {
		return err
	}
	return a.configSvc.DeleteCustomChannel(channelID)
}

func (a *App) ReorderChannels(orderedIDs []string) error {
	return a.configSvc.ReorderChannels(orderedIDs)
}

func (a *App) ExportConfig() (string, error) {
	data, err := a.configioSvc.Export()
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (a *App) ImportConfig(jsonStr string) error {
	return a.configioSvc.Import([]byte(jsonStr))
}

func (a *App) TestCustomChannel(channelID string) (map[string]any, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return nil, fmt.Errorf("channel not found")
	}
	return a.testConnectivity(ch, true)
}

func (a *App) TestChannelDirect(channelID string) (map[string]any, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return nil, fmt.Errorf("channel not found")
	}
	return a.testConnectivity(ch, false)
}

// testConnectivity checks whether the channel's API is reachable via a lightweight request.
// When useGateway is true, it sends a minimal request through the local gateway.
// When false, it sends a GET to the channel's models endpoint directly.
func (a *App) testConnectivity(ch config.Channel, useGateway bool) (map[string]any, error) {
	apiKey := ""
	if len(ch.APIKeys) > 0 {
		apiKey = ch.APIKeys[0]
	} else if ch.APIKey != "" {
		apiKey = ch.APIKey
	}
	if apiKey == "" && ch.ChannelID != "" {
		// The key lives only in the keychain and is usually empty in the config object; read it once more before testing, otherwise apikey channels are wrongly judged as unconfigured.
		if key, err := keychain.GetChannelKey(ch.ChannelID); err == nil {
			apiKey = key
		}
	}

	channelID := ch.ChannelID

	if !useGateway {
		// Direct connectivity check: GET {base_url}/v1/models (do not re-append /v1 when already present); on failure fall back to /models and the root URL.
		// Free noauth channels have no key, so they cannot be failed outright here: attach Authorization only when it is non-empty.
		baseURL := strings.TrimRight(ch.BaseURL, "/")
		endpoints := []string{baseURL + "/v1/models", baseURL + "/models", baseURL}
		if strings.HasSuffix(baseURL, "/v1") {
			endpoints = []string{baseURL + "/models", baseURL}
		}
		var lastErr string
		lastStatus := 0
		for _, url := range endpoints {
			req, err := http.NewRequest(http.MethodGet, url, nil)
			if err != nil {
				continue
			}
			if apiKey != "" {
				req.Header.Set("Authorization", "Bearer "+apiKey)
			}
			client := &http.Client{Timeout: 8 * time.Second}
			resp, err := client.Do(req)
			if err != nil {
				lastErr = fmt.Sprintf("connectivity test failed: %v", err)
				continue
			}
			resp.Body.Close()
			lastStatus = resp.StatusCode

			// Only 2xx counts as the channel being available; treating 401/403/404/5xx as success would mislead the user into thinking the Key is correct.
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				_ = a.configSvc.UpdateChannelHealth(channelID, "healthy")
				return map[string]any{
					"success":     true,
					"message":     fmt.Sprintf("channel API is reachable (HTTP %d)", resp.StatusCode),
					"status_code": resp.StatusCode,
				}, nil
			}

			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				_ = a.configSvc.UpdateChannelHealth(channelID, "unhealthy")
				result := map[string]any{
					"success":     false,
					"status_code": resp.StatusCode,
					"needs_auth":  true,
				}
				if apiKey == "" {
					result["message"] = fmt.Sprintf("端点可达，但需要补充 API Key/Cookie（HTTP %d）", resp.StatusCode)
				} else {
					result["message"] = fmt.Sprintf("鉴权失败：API Key 无效或权限不足（HTTP %d）", resp.StatusCode)
				}
				return result, nil
			}

			if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
				// Some gateways do not expose the models endpoint, so continue trying the next candidate URL.
				lastErr = fmt.Sprintf("models endpoint not found (HTTP %d)", resp.StatusCode)
				continue
			}

			lastErr = fmt.Sprintf("server returned status %d", resp.StatusCode)
		}
		_ = a.configSvc.UpdateChannelHealth(channelID, "unhealthy")
		result := map[string]any{
			"success": false,
			"error":   lastErr,
		}
		if lastStatus != 0 {
			result["status_code"] = lastStatus
		}
		return result, nil
	}

	// Via local gateway: send a minimal chat completion to verify the pipeline
	if !a.gatewaySvc.IsRunning() {
		return map[string]any{
			"success": false,
			"error":   "local gateway is not running, start it first",
		}, nil
	}

	token, err := a.localTokenStore.GetOrCreate()
	if err != nil {
		return nil, err
	}

	port := a.gatewaySvc.GetListenPort()
	// Probe with the model the channel itself declares: a fixed gpt-4o-mini would make channels offering only free models always fail the test.
	testModel := "gpt-4o-mini"
	if len(ch.Models) > 0 && strings.TrimSpace(ch.Models[0]) != "" {
		testModel = ch.Models[0]
	}
	body := map[string]any{
		"model":      testModel,
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
		"max_tokens": 1,
		"stream":     false,
	}
	bodyBytes, _ := json.Marshal(body)

	req, err := http.NewRequest(http.MethodPost,
		fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", port),
		bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		_ = a.configSvc.UpdateChannelHealth(channelID, "unhealthy")
		return map[string]any{
			"success": false,
			"error":   fmt.Sprintf("gateway connectivity test failed: %v", err),
		}, nil
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		_ = a.configSvc.UpdateChannelHealth(channelID, "healthy")
		return map[string]any{
			"success":     true,
			"message":     "channel is reachable via local gateway",
			"status_code": resp.StatusCode,
		}, nil
	}

	_ = a.configSvc.UpdateChannelHealth(channelID, "unhealthy")
	return map[string]any{
		"success":     false,
		"error":       fmt.Sprintf("gateway returned HTTP %d", resp.StatusCode),
		"status_code": resp.StatusCode,
	}, nil
}

func (a *App) DiscoverModels(channelID string) ([]discovery.DiscoveredModel, error) {
	return a.discoverySvc.DiscoverModels(channelID)
}

// GetChannelSubscriptionStatus returns the token status of subscription-type account channels (P2-6). The return value contains only timestamps and error summaries,
// never the access token / refresh token / client secret.
func (a *App) GetChannelSubscriptionStatus(channelID string) (providers.OAuthTokenStatus, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return providers.OAuthTokenStatus{}, fmt.Errorf("channel not found")
	}
	return a.gatewaySvc.SubscriptionStatus(ch), nil
}

// RefreshChannelSubscriptionToken immediately forces a refresh of the subscription account token (P2-6).
func (a *App) RefreshChannelSubscriptionToken(channelID string) (providers.OAuthTokenStatus, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return providers.OAuthTokenStatus{}, fmt.Errorf("channel not found")
	}
	return a.gatewaySvc.RefreshSubscriptionToken(ch)
}

func (a *App) FetchModelsFromURL(modelsURL, apiKey string) (map[string]any, error) {
	// The user-provided URL is sent along with the channel key: restrict the scheme and target, and forbid cross-host redirects (CL-S19).
	if err := urlguard.ValidateSecureURL(modelsURL, true); err != nil {
		return nil, err
	}
	if u, err := neturl.Parse(modelsURL); err != nil {
		return nil, fmt.Errorf("invalid models URL: %w", err)
	} else if err := urlguard.RejectLinkLocalHost(u.Host); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(a.ctx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)

	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: urlguard.SecureRedirect}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch models: %w", err)
	}
	defer resp.Body.Close()

	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	// Extract model IDs from OpenAI-compatible response
	var modelNames []string
	if data, ok := result["data"].([]any); ok {
		for _, item := range data {
			if m, ok := item.(map[string]any); ok {
				if id, ok := m["id"].(string); ok {
					modelNames = append(modelNames, id)
				}
			}
		}
	}

	return map[string]any{
		"models": modelNames,
		"total":  len(modelNames),
	}, nil
}

func (a *App) SyncCustomChannelsToCloud(channels []map[string]any) (map[string]any, error) {
	if !a.authSvc.IsLoggedIn() {
		return nil, fmt.Errorf("not logged in")
	}

	baseURL := a.configSvc.GetPlatformAPIBaseURL()
	token := a.authSvc.GetPlatformToken()

	body := map[string]any{"channels": channels}
	bodyBytes, _ := json.Marshal(body)

	req, err := http.NewRequestWithContext(a.ctx, http.MethodPost,
		baseURL+"/tenant-admin/channels/sync-custom", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	if resp.StatusCode >= 400 {
		errMsg, _ := result["error"].(string)
		return nil, fmt.Errorf("server error (%d): %s", resp.StatusCode, errMsg)
	}

	return result, nil
}

// wireProtocolForChannel infers the wire protocol from provider and base_url.
func wireProtocolForChannel(ch config.Channel) string {
	provider := strings.ToLower(ch.ProviderType)
	base := strings.ToLower(ch.BaseURL)
	switch {
	case strings.Contains(provider, "anthropic") || strings.Contains(base, "anthropic.com"):
		return "anthropic"
	case strings.Contains(provider, "gemini") || strings.Contains(provider, "vertex") ||
		strings.Contains(provider, "google") || strings.Contains(base, "generativelanguage"):
		return "gemini"
	case strings.Contains(provider, "responses"):
		return "openai-responses"
	default:
		return "openai-chat"
	}
}

func (a *App) UpdateDefaultModel(modelName, channelID string) error {
	a.configSvc.SetDefaultModel(modelName, channelID)
	return nil
}

func convertPlatformChannels(items []map[string]interface{}) []config.Channel {
	result := make([]config.Channel, 0, len(items))
	for _, item := range items {
		channel := config.Channel{
			ChannelType:            "platform",
			Enabled:                true,
			HealthStatus:           "healthy",
			ProviderSpecificConfig: map[string]string{},
		}
		if value, ok := item["channel_id"].(string); ok {
			channel.ChannelID = value
		}
		if value, ok := item["provider_type"].(string); ok {
			channel.ProviderType = value
		}
		if value, ok := item["display_name"].(string); ok {
			channel.DisplayName = value
		}
		if value, ok := item["base_url"].(string); ok {
			channel.BaseURL = value
		}
		if value, ok := item["enabled"].(bool); ok {
			channel.Enabled = value
		}
		if values, ok := item["models"].([]interface{}); ok {
			models := make([]string, 0, len(values))
			for _, raw := range values {
				model, ok := raw.(map[string]interface{})
				if !ok {
					continue
				}
				if modelName, ok := model["model_name"].(string); ok {
					models = append(models, modelName)
				} else if modelID, ok := model["model_id"].(string); ok {
					models = append(models, modelID)
				}
			}
			channel.Models = models
		}
		result = append(result, channel)
	}
	return result
}

func emptyStringToNil(value string) any {
	if value == "" {
		return nil
	}
	return value
}
