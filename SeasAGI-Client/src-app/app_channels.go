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

// FreeChannelsResult 是免费通道拉取结果：区分"未登录 / 拉取失败 / 确实为空"，
// 避免前端把三种情况都渲染成空白。
type FreeChannelsResult struct {
	LoggedIn bool             `json:"logged_in"`
	Channels []map[string]any `json:"channels"`
	Error    string           `json:"error,omitempty"`
}

// FetchFreeChannels pulls the free channel seed list from the enterprise server (preferred) or the platform API for display in the Token market.
func (a *App) FetchFreeChannels() FreeChannelsResult {
	if !a.authSvc.IsLoggedIn() {
		return FreeChannelsResult{LoggedIn: false, Channels: []map[string]any{}}
	}
	seeds, err := a.authSvc.FetchFreeChannels(a.ctx)
	if err != nil {
		return FreeChannelsResult{LoggedIn: true, Channels: []map[string]any{}, Error: err.Error()}
	}
	if seeds == nil {
		seeds = []map[string]any{}
	}
	return FreeChannelsResult{LoggedIn: true, Channels: seeds}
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
		// 密钥只存在 keychain，配置对象里通常是空的；测试前补读一次，否则 apikey 通道会被误判为未配置。
		if key, err := keychain.GetChannelKey(ch.ChannelID); err == nil {
			apiKey = key
		}
	}

	channelID := ch.ChannelID

	if !useGateway {
		// Direct connectivity check: GET {base_url}/v1/models (or /models as fallback)
		// 免费 noauth 通道没有密钥，这里不能直接判失败：只在不为空时附带 Authorization。
		baseURL := strings.TrimRight(ch.BaseURL, "/")
		endpoints := []string{baseURL + "/v1/models", baseURL + "/models", baseURL}
		var lastErr string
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
			if resp.StatusCode < 500 {
				_ = a.configSvc.UpdateChannelHealth(channelID, "healthy")
				result := map[string]any{
					"success":     true,
					"message":     fmt.Sprintf("channel API is reachable (HTTP %d)", resp.StatusCode),
					"status_code": resp.StatusCode,
				}
				if (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) && apiKey == "" {
					result["needs_auth"] = true
					result["message"] = fmt.Sprintf("端点可达，但需要补充 API Key/Cookie（HTTP %d）", resp.StatusCode)
				}
				return result, nil
			}
			lastErr = fmt.Sprintf("server returned status %d", resp.StatusCode)
		}
		_ = a.configSvc.UpdateChannelHealth(channelID, "unhealthy")
		return map[string]any{
			"success": false,
			"error":   lastErr,
		}, nil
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
	// 用该通道自己声明的模型做探活：固定 gpt-4o-mini 会让只提供免费模型的通道永远测试失败。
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

// GetChannelSubscriptionStatus 返回订阅型账户通道的令牌状态（P2-6）。返回值只含时间与错误摘要，
// 绝不包含 access token / refresh token / client secret。
func (a *App) GetChannelSubscriptionStatus(channelID string) (providers.OAuthTokenStatus, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return providers.OAuthTokenStatus{}, fmt.Errorf("channel not found")
	}
	return a.gatewaySvc.SubscriptionStatus(ch), nil
}

// RefreshChannelSubscriptionToken 立即强制刷新订阅账户令牌（P2-6）。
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
