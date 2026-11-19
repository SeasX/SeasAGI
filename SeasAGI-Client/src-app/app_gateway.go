package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/SeasAGI/SeasAGI-Client/internal/network"
)

func (a *App) StartLocalGateway() error {
	go a.gatewaySvc.Start(a.ctx)
	return nil
}

func (a *App) StopLocalGateway() error {
	a.gatewaySvc.Stop()
	return nil
}

func (a *App) GetRuntimeStatus() map[string]any {
	cfg := a.configSvc.GetConfig()
	return map[string]any{
		"gateway_running":    a.gatewaySvc.IsRunning(),
		"listen_port":        a.gatewaySvc.GetListenPort(),
		"default_model":      emptyStringToNil(cfg.DefaultModel),
		"default_channel_id": emptyStringToNil(cfg.DefaultChannelID),
	}
}

// GetComboRouteMetrics returns combo-level route metrics from the gateway
func (a *App) GetComboRouteMetrics() []map[string]any {
	metrics := a.gatewaySvc.GetComboRouteMetrics()
	result := make([]map[string]any, 0, len(metrics))
	for _, m := range metrics {
		result = append(result, map[string]any{
			"combo_name":         m.ComboName,
			"total_requests":     m.TotalRequests,
			"total_fallbacks":    m.TotalFallbacks,
			"step1_success":      m.Step1Success,
			"last_step_fallback": m.LastStepFallback,
			"step1_hit_rate":     m.Step1HitRate,
			"last_step_hit_rate": m.LastStepHitRate,
			"avg_attempts":       m.AvgAttempts,
			"task_type":          m.TaskType,
		})
	}
	return result
}

// GetLocalAccessTokenStatus returns whether the local token exists and its masked value.
// The renderer no longer holds the full token; copy actions are written to the system clipboard by the backend directly (CL-S5).
func (a *App) GetLocalAccessTokenStatus() (map[string]any, error) {
	token, err := a.localTokenStore.Get()
	if err != nil || token == "" {
		token, err = a.localTokenStore.GetOrCreate()
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"present": token != "", "masked": maskToken(token)}, nil
}

// CopyLocalAccessToken writes the full local token to the system clipboard; the plaintext never passes through the renderer.
func (a *App) CopyLocalAccessToken() error {
	token, err := a.localTokenStore.GetOrCreate()
	if err != nil {
		return err
	}
	return runtime.ClipboardSetText(a.ctx, token)
}

// CopyGatewaySnippet copies the integration snippet (Base URL + API Key); the plaintext is assembled by the backend.
func (a *App) CopyGatewaySnippet() error {
	token, err := a.localTokenStore.GetOrCreate()
	if err != nil {
		return err
	}
	text := fmt.Sprintf("Base URL: http://127.0.0.1:%d/v1\nAPI Key: %s", a.gatewaySvc.GetListenPort(), token)
	return runtime.ClipboardSetText(a.ctx, text)
}

// ResetLocalAccessToken rotates the local token and returns the new masked status (never the plaintext).
func (a *App) ResetLocalAccessToken() (map[string]any, error) {
	token, err := a.localTokenStore.Reset()
	if err != nil {
		return nil, err
	}
	a.gatewaySvc.SetAccessToken(token)
	// The token injected into MITM intercepted forwards must be updated in sync, so intercepted requests are not rejected with 401 due to the old token.
	if a.mitmMgr != nil {
		a.mitmMgr.SetAccessToken(token)
	}
	return map[string]any{"present": true, "masked": maskToken(token)}, nil
}

// maskToken keeps only the first and last 4 characters so the renderer never receives usable credentials.
func maskToken(token string) string {
	if len(token) <= 8 {
		return strings.Repeat("•", len(token))
	}
	return token[:4] + "••••" + token[len(token)-4:]
}

func (a *App) SetAutoLaunch(enabled bool) error {
	if err := network.SetAutoLaunch(enabled); err != nil {
		return err
	}
	return a.configSvc.SetAutoLaunch(enabled)
}

func (a *App) ChatCompletion(messages []map[string]any, model string) (map[string]any, error) {
	body := map[string]any{
		"model":    model,
		"messages": messages,
		// The local gateway detects this flag and appends _combo_steps/_intent diagnostic fields to non-streaming responses
		"_seasagi_debug": true,
	}
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	// P8: Grant-based routing — if a grant is selected, send directly to relay gateway
	grantID := a.configSvc.GetSelectedGrantID()
	grantRelayURL := a.configSvc.GetSelectedGrantRelayURL()
	if grantID != "" && grantRelayURL != "" {
		targetURL := strings.TrimRight(grantRelayURL, "/") + "/v1/chat/completions"
		req, err := http.NewRequestWithContext(a.ctx, http.MethodPost, targetURL, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, fmt.Errorf("failed to create request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Grant-Id", grantID)

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("relay gateway request failed: %w", err)
		}
		defer resp.Body.Close()

		respBytes, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("failed to read response: %w", err)
		}

		var result map[string]any
		if err := json.Unmarshal(respBytes, &result); err != nil {
			return nil, fmt.Errorf("failed to parse response: %w", err)
		}
		result["_gateway_status"] = resp.StatusCode
		result["_grant_id"] = grantID
		result["_curl_command"] = buildCurlCommand(targetURL, "X-Grant-Id: "+grantID, string(bodyBytes))
		return result, nil
	}

	// Default: local gateway routing
	gatewayPort := a.gatewaySvc.GetListenPort()
	if gatewayPort == 0 {
		return nil, fmt.Errorf("local gateway is not running")
	}

	token, err := a.localTokenStore.GetOrCreate()
	if err != nil {
		return nil, fmt.Errorf("failed to get access token: %w", err)
	}

	req, err := http.NewRequestWithContext(a.ctx, http.MethodPost,
		fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", gatewayPort),
		bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gateway request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	var result map[string]any
	if err := json.Unmarshal(respBytes, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	result["_gateway_status"] = resp.StatusCode
	result["_gateway_port"] = gatewayPort

	// Build curl command for debugging。
	// Security: the real token must never be returned to the frontend (it could leak via screenshots/copy), so an environment variable placeholder is used uniformly.
	// Users can export a variable with the same name in their own terminal to reproduce.
	result["_curl_command"] = buildCurlCommand(
		fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", gatewayPort),
		curlChannelKeyAuthHeader,
		string(bodyBytes),
	)

	return result, nil
}

// curlChannelKeyAuthHeader is the upstream channel key placeholder used when Playground returns a curl command.
// The real channel key / local token stays in-process only and never appears in any returned data.
const curlChannelKeyAuthHeader = "Bearer $SEASAGI_CHANNEL_KEY"

// curlLocalTokenAuthHeader is the token placeholder used when calling the local gateway (CL-S2).
const curlLocalTokenAuthHeader = "Bearer $SEASAGI_LOCAL_TOKEN"

func buildCurlCommand(url, authHeader, bodyJSON string) string {
	escapedBody := strings.ReplaceAll(bodyJSON, "'", "'\\''")
	return fmt.Sprintf("curl -X POST '%s' \\\n  -H 'Content-Type: application/json' \\\n  -H 'Authorization: %s' \\\n  -d '%s'", url, authHeader, escapedBody)
}

func (a *App) ChatCompletionForChannel(channelID string, messages []map[string]any, model string) (map[string]any, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return nil, fmt.Errorf("channel not found: %s", channelID)
	}

	apiKey := ""
	if len(ch.APIKeys) > 0 {
		apiKey = ch.APIKeys[0]
	} else if ch.APIKey != "" {
		apiKey = ch.APIKey
	}
	if apiKey == "" {
		return nil, fmt.Errorf("no API key configured for channel %s", channelID)
	}

	body := map[string]any{
		"model":    model,
		"messages": messages,
	}
	bodyBytes, _ := json.Marshal(body)

	baseURL := strings.TrimRight(ch.BaseURL, "/")
	req, err := http.NewRequestWithContext(a.ctx, http.MethodPost,
		baseURL+"/chat/completions", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("channel request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	var result map[string]any
	if err := json.Unmarshal(respBytes, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	result["_channel_id"] = channelID
	result["_channel_name"] = ch.DisplayName
	result["_status_code"] = resp.StatusCode

	// Build curl command for debugging。
	// Security: the upstream channel key must never appear in returned content (it would leak via Playground screenshots/logs),
	// so only the environment variable placeholder is returned.
	result["_curl_command"] = buildCurlCommand(
		baseURL+"/chat/completions",
		curlChannelKeyAuthHeader,
		string(bodyBytes),
	)

	return result, nil
}

func (a *App) ImageGeneration(prompt string, model string, params map[string]any) (map[string]any, error) {
	gatewayPort := a.gatewaySvc.GetListenPort()
	if gatewayPort == 0 {
		return nil, fmt.Errorf("local gateway is not running")
	}

	body := map[string]any{
		"model":  model,
		"prompt": prompt,
	}
	for k, v := range params {
		body[k] = v
	}
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	token, err := a.localTokenStore.GetOrCreate()
	if err != nil {
		return nil, fmt.Errorf("failed to get access token: %w", err)
	}

	req, err := http.NewRequestWithContext(a.ctx, http.MethodPost,
		fmt.Sprintf("http://127.0.0.1:%d/v1/images/generations", gatewayPort),
		bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gateway request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	var result map[string]any
	if err := json.Unmarshal(respBytes, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	result["_gateway_status"] = resp.StatusCode
	result["_gateway_port"] = gatewayPort
	// Security: the local gateway token must likewise never be returned to the frontend; only environment-variable placeholders are provided (CL-S2).
	result["_curl_command"] = buildCurlCommand(
		fmt.Sprintf("http://127.0.0.1:%d/v1/images/generations", gatewayPort),
		curlLocalTokenAuthHeader,
		string(bodyBytes),
	)

	return result, nil
}

func (a *App) ImageGenerationForChannel(channelID string, prompt string, model string, params map[string]any) (map[string]any, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return nil, fmt.Errorf("channel not found: %s", channelID)
	}

	apiKey := ""
	if len(ch.APIKeys) > 0 {
		apiKey = ch.APIKeys[0]
	} else if ch.APIKey != "" {
		apiKey = ch.APIKey
	}
	if apiKey == "" {
		return nil, fmt.Errorf("no API key configured for channel %s", channelID)
	}

	body := map[string]any{
		"model":  model,
		"prompt": prompt,
	}
	for k, v := range params {
		body[k] = v
	}
	bodyBytes, _ := json.Marshal(body)

	baseURL := strings.TrimRight(ch.BaseURL, "/")
	req, err := http.NewRequestWithContext(a.ctx, http.MethodPost,
		baseURL+"/images/generations", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("channel request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	var result map[string]any
	if err := json.Unmarshal(respBytes, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	result["_channel_id"] = channelID
	result["_channel_name"] = ch.DisplayName
	result["_status_code"] = resp.StatusCode
	// Security: upstream channel keys must not be returned to the frontend (leak via screenshots/logs); only environment-variable placeholders are provided (CL-S2).
	result["_curl_command"] = buildCurlCommand(
		baseURL+"/images/generations",
		curlChannelKeyAuthHeader,
		string(bodyBytes),
	)

	return result, nil
}

func (a *App) VideoGeneration(prompt string, model string, params map[string]any) (map[string]any, error) {
	gatewayPort := a.gatewaySvc.GetListenPort()
	if gatewayPort == 0 {
		return nil, fmt.Errorf("local gateway is not running")
	}

	body := map[string]any{
		"model":  model,
		"prompt": prompt,
	}
	for k, v := range params {
		body[k] = v
	}
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	token, err := a.localTokenStore.GetOrCreate()
	if err != nil {
		return nil, fmt.Errorf("failed to get access token: %w", err)
	}

	req, err := http.NewRequestWithContext(a.ctx, http.MethodPost,
		fmt.Sprintf("http://127.0.0.1:%d/v1/videos/generations", gatewayPort),
		bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gateway request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	var result map[string]any
	if err := json.Unmarshal(respBytes, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	result["_gateway_status"] = resp.StatusCode
	result["_gateway_port"] = gatewayPort
	// Security: the local gateway token must likewise never be returned to the frontend; only environment-variable placeholders are provided (CL-S2).
	result["_curl_command"] = buildCurlCommand(
		fmt.Sprintf("http://127.0.0.1:%d/v1/videos/generations", gatewayPort),
		curlLocalTokenAuthHeader,
		string(bodyBytes),
	)

	return result, nil
}

func (a *App) VideoGenerationForChannel(channelID string, prompt string, model string, params map[string]any) (map[string]any, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return nil, fmt.Errorf("channel not found: %s", channelID)
	}

	apiKey := ""
	if len(ch.APIKeys) > 0 {
		apiKey = ch.APIKeys[0]
	} else if ch.APIKey != "" {
		apiKey = ch.APIKey
	}
	if apiKey == "" {
		return nil, fmt.Errorf("no API key configured for channel %s", channelID)
	}

	body := map[string]any{
		"model":  model,
		"prompt": prompt,
	}
	for k, v := range params {
		body[k] = v
	}
	bodyBytes, _ := json.Marshal(body)

	baseURL := strings.TrimRight(ch.BaseURL, "/")
	req, err := http.NewRequestWithContext(a.ctx, http.MethodPost,
		baseURL+"/videos/generations", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("channel request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	var result map[string]any
	if err := json.Unmarshal(respBytes, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	result["_channel_id"] = channelID
	result["_channel_name"] = ch.DisplayName
	result["_status_code"] = resp.StatusCode
	// Security: upstream channel keys must not be returned to the frontend (leak via screenshots/logs); only environment-variable placeholders are provided (CL-S2).
	result["_curl_command"] = buildCurlCommand(
		baseURL+"/videos/generations",
		curlChannelKeyAuthHeader,
		string(bodyBytes),
	)

	return result, nil
}
