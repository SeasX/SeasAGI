package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/network"
	"github.com/SeasAGI/SeasAGI-Client/internal/urlguard"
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

// playgroundHTTPClient 是 Playground 即时测试统一使用的 HTTP 客户端。
// 之前使用 http.DefaultClient：没有超时，上游挂起时 Playground 会永久 loading；
// 也没有重定向策略，携带凭据的请求可能被 30x 带到其他主机。这里统一收紧。
var playgroundHTTPClient = &http.Client{
	Timeout:       120 * time.Second,
	CheckRedirect: urlguard.SecureRedirect,
}

// playgroundPost 统一发起 Playground 请求，返回解析后的 JSON 与 HTTP 状态码。
// 上游返回非 JSON（例如网关 404 文本、HTML 错误页）时不再抛出 "failed to parse response" 而丢掉状态码，
// 而是把状态码与响应体摘要放进 error.message，让用户看到真实原因。
func playgroundPost(ctx context.Context, targetURL string, headers map[string]string, body []byte) (map[string]any, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return nil, 0, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := playgroundHTTPClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("failed to read response: %w", err)
	}

	var result map[string]any
	if err := json.Unmarshal(respBytes, &result); err != nil {
		msg := strings.TrimSpace(string(respBytes))
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
		if msg == "" {
			msg = fmt.Sprintf("upstream returned HTTP %d with an empty body", resp.StatusCode)
		}
		return map[string]any{"error": map[string]any{"message": msg}}, resp.StatusCode, nil
	}
	return result, resp.StatusCode, nil
}

// validateChannelURL 对直连通道地址做与 FetchModelsFromURL 相同的校验（CL-S19），
// 防止自定义 BaseURL 把渠道 Key 发往内网或链路本地地址。
func validateChannelURL(raw string) error {
	if err := urlguard.ValidateSecureURL(raw, true); err != nil {
		return err
	}
	u, err := neturl.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid channel url: %w", err)
	}
	return urlguard.RejectLinkLocalHost(u.Host)
}

// channelAPIKey 取通道的第一枚可用 Key（与转发链路一致：优先 APIKeys）。
func channelAPIKey(ch config.Channel) string {
	if len(ch.APIKeys) > 0 {
		return ch.APIKeys[0]
	}
	return ch.APIKey
}

// PlaygroundOptions 是 Playground 可选请求参数；零值表示使用上游默认。
type PlaygroundOptions struct {
	SystemPrompt string  `json:"system_prompt,omitempty"`
	Temperature  float64 `json:"temperature,omitempty"`
	MaxTokens    int     `json:"max_tokens,omitempty"`
}

// streamHTTPClient 用于流式请求：不设整体 Timeout（长回答会被 120s 截断），
// 取消依赖前端调用 CancelChatCompletion 取消 context。
var streamHTTPClient = &http.Client{
	CheckRedirect: urlguard.SecureRedirect,
}

// playgroundStreamEvent 是推送给前端的流式事件负载。
type playgroundStreamEvent struct {
	RequestID string `json:"request_id"`
	Delta     string `json:"delta,omitempty"`
	Done      bool   `json:"done,omitempty"`
	Error     string `json:"error,omitempty"`
	// Code 是网关返回的结构化错误码（如 grant_exhausted），前端据此给出续费引导（R1-1）。
	Code string `json:"code,omitempty"`
	Curl string `json:"curl,omitempty"` // done 事件附带复现命令，凭证为环境变量占位符
}

var (
	playgroundStreamsMu sync.Mutex
	playgroundStreams   = map[string]context.CancelFunc{}
)

const playgroundStreamEventName = "playground:stream"

// ChatCompletionStream 发起流式对话：增量内容通过 playground:stream 事件推送，
// 返回 request_id 供前端调用 CancelChatCompletion 停止。
// channelID 为空表示走本地网关（含 Combo 与 Token 市场 Grant 路由），否则直连该通道。
func (a *App) ChatCompletionStream(messages []map[string]any, model string, channelID string, options PlaygroundOptions) (string, error) {
	var targetURL string
	headers := map[string]string{}

	if channelID == "" {
		gatewayPort := a.gatewaySvc.GetListenPort()
		if gatewayPort == 0 {
			return "", fmt.Errorf("local gateway is not running")
		}
		token, err := a.localTokenStore.GetOrCreate()
		if err != nil {
			return "", fmt.Errorf("failed to get access token: %w", err)
		}
		targetURL = fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", gatewayPort)
		headers["Authorization"] = "Bearer " + token
	} else if config.IsMarketGrantChannelID(channelID) {
		// Playground 直选订阅（R2-3）：仍经本地网关转发，用请求头指定 Grant 与中转地址，
		// 复用与 Combo grant 步骤完全一致的 market-first 转发链路。
		gatewayPort := a.gatewaySvc.GetListenPort()
		if gatewayPort == 0 {
			return "", fmt.Errorf("local gateway is not running")
		}
		token, err := a.localTokenStore.GetOrCreate()
		if err != nil {
			return "", fmt.Errorf("failed to get access token: %w", err)
		}
		grantID := strings.TrimPrefix(channelID, config.MarketGrantChannelPrefix)
		relayURL := a.marketRelayURL()
		if relayURL == "" {
			return "", fmt.Errorf("no token market relay gateway available; open Token Market and select a subscription first")
		}
		targetURL = fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", gatewayPort)
		headers["Authorization"] = "Bearer " + token
		headers[config.HeaderMarketGrant] = grantID
		headers[config.HeaderMarketRelay] = relayURL
	} else {
		ch, ok := a.configSvc.GetChannel(channelID)
		if !ok {
			return "", fmt.Errorf("channel not found: %s", channelID)
		}
		apiKey := channelAPIKey(ch)
		if apiKey == "" {
			return "", fmt.Errorf("no API key configured for channel %s", channelID)
		}
		if proto := wireProtocolForChannel(ch); proto != "openai-chat" {
			return "", fmt.Errorf("channel %s speaks %s protocol; streaming direct testing supports OpenAI Chat only — switch the channel selector to auto (gateway routing)", channelID, proto)
		}
		targetURL = strings.TrimRight(ch.BaseURL, "/") + "/chat/completions"
		if err := validateChannelURL(targetURL); err != nil {
			return "", err
		}
		headers["Authorization"] = "Bearer " + apiKey
	}

	// 注入 system prompt 与采样参数
	outgoing := make([]map[string]any, 0, len(messages)+1)
	if strings.TrimSpace(options.SystemPrompt) != "" {
		outgoing = append(outgoing, map[string]any{"role": "system", "content": options.SystemPrompt})
	}
	outgoing = append(outgoing, messages...)

	body := map[string]any{
		"model":    model,
		"messages": outgoing,
		"stream":   true,
	}
	if options.Temperature > 0 {
		body["temperature"] = options.Temperature
	}
	if options.MaxTokens > 0 {
		body["max_tokens"] = options.MaxTokens
	}
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("failed to marshal request: %w", err)
	}

	reqID := fmt.Sprintf("ps_%d", time.Now().UnixNano())
	ctx, cancel := context.WithCancel(a.ctx)
	playgroundStreamsMu.Lock()
	playgroundStreams[reqID] = cancel
	playgroundStreamsMu.Unlock()

	// 复现命令：凭证一律为环境变量占位符，便于用户排查但不泄露密钥。
	curlHeader := curlLocalTokenAuthHeader
	if channelID != "" {
		curlHeader = curlChannelKeyAuthHeader
	}
	curlCmd := buildCurlCommand(targetURL, []string{curlHeader}, string(bodyBytes))

	go a.runPlaygroundStream(ctx, reqID, targetURL, headers, bodyBytes, curlCmd)
	return reqID, nil
}

// parsePlaygroundError 解析网关错误响应，保留结构化错误码，供前端做续费引导（R1-1）。
// 兼容两种形态：{"error":{"message","code"}} 与 {"error":"...","code":"..."}。
func parsePlaygroundError(reqID string, status int, body []byte) playgroundStreamEvent {
	text := strings.TrimSpace(string(body))
	evt := playgroundStreamEvent{RequestID: reqID, Error: text}
	var wrapped struct {
		Error struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
		Code string `json:"code"`
	}
	if json.Unmarshal(body, &wrapped) == nil {
		if wrapped.Error.Code != "" {
			evt.Code = wrapped.Error.Code
		}
		if wrapped.Error.Message != "" {
			evt.Error = wrapped.Error.Message
		}
		if evt.Code == "" && wrapped.Code != "" {
			evt.Code = wrapped.Code
		}
	}
	if evt.Error == "" {
		evt.Error = fmt.Sprintf("upstream returned HTTP %d", status)
	}
	return evt
}

// runPlaygroundStream 在后台读取 SSE 并推送事件；无论成功、失败还是取消，最后都会发送 done 事件。
func (a *App) runPlaygroundStream(ctx context.Context, reqID, targetURL string, headers map[string]string, body []byte, curlCmd string) {
	defer func() {
		playgroundStreamsMu.Lock()
		if cancel, ok := playgroundStreams[reqID]; ok {
			delete(playgroundStreams, reqID)
			cancel()
		}
		playgroundStreamsMu.Unlock()
		runtime.EventsEmit(a.ctx, playgroundStreamEventName, playgroundStreamEvent{RequestID: reqID, Done: true, Curl: curlCmd})
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		runtime.EventsEmit(a.ctx, playgroundStreamEventName, playgroundStreamEvent{RequestID: reqID, Error: err.Error()})
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := streamHTTPClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return // 用户主动取消，不再报错
		}
		runtime.EventsEmit(a.ctx, playgroundStreamEventName, playgroundStreamEvent{RequestID: reqID, Error: "upstream request failed: " + err.Error()})
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		evt := parsePlaygroundError(reqID, resp.StatusCode, msg)
		runtime.EventsEmit(a.ctx, playgroundStreamEventName, evt)
		return
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Error any `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil {
			runtime.EventsEmit(a.ctx, playgroundStreamEventName, playgroundStreamEvent{RequestID: reqID, Error: fmt.Sprintf("%v", chunk.Error)})
			return
		}
		if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
			runtime.EventsEmit(a.ctx, playgroundStreamEventName, playgroundStreamEvent{RequestID: reqID, Delta: chunk.Choices[0].Delta.Content})
		}
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		runtime.EventsEmit(a.ctx, playgroundStreamEventName, playgroundStreamEvent{RequestID: reqID, Error: "stream read failed: " + err.Error()})
	}
}

// CancelChatCompletion 停止进行中的流式请求。
func (a *App) CancelChatCompletion(requestID string) error {
	playgroundStreamsMu.Lock()
	cancel, ok := playgroundStreams[requestID]
	if ok {
		delete(playgroundStreams, requestID)
	}
	playgroundStreamsMu.Unlock()
	if ok {
		cancel()
	}
	return nil
}

func (a *App) ChatCompletion(messages []map[string]any, model string) (map[string]any, error) {
	// 契约与本地网关 forwardViaGrant 保持一致：/relay/* 路径 + Bearer 平台令牌 + X-Grant-Id，
	// 并且不携带 _seasagi_debug（该字段只由本地网关识别）。
	grantID := a.configSvc.GetSelectedGrantID()
	grantRelayURL := a.configSvc.GetSelectedGrantRelayURL()
	if grantID != "" && grantRelayURL != "" {
		platformToken := a.authSvc.GetPlatformToken()
		if platformToken == "" {
			return nil, fmt.Errorf("cloud login required to test a token-market subscription")
		}
		grantBody, err := json.Marshal(map[string]any{"model": model, "messages": messages})
		if err != nil {
			return nil, fmt.Errorf("failed to marshal request: %w", err)
		}
		targetURL := strings.TrimRight(grantRelayURL, "/") + "/relay/chat/completions"
		result, statusCode, err := playgroundPost(a.ctx, targetURL, map[string]string{
			"Authorization": "Bearer " + platformToken,
			"X-Grant-Id":    grantID,
		}, grantBody)
		if err != nil {
			return nil, fmt.Errorf("relay gateway request failed: %w", err)
		}
		result["_gateway_status"] = statusCode
		result["_grant_id"] = grantID
		result["_curl_command"] = buildCurlCommand(targetURL,
			[]string{curlPlatformTokenAuthHeader, curlGrantIDHeader},
			string(grantBody))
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

	body, err := json.Marshal(map[string]any{
		"model":    model,
		"messages": messages,
		// The local gateway detects this flag and appends _combo_steps/_intent diagnostic fields to non-streaming responses
		"_seasagi_debug": true,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	targetURL := fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", gatewayPort)
	result, statusCode, err := playgroundPost(a.ctx, targetURL, map[string]string{
		"Authorization": "Bearer " + token,
	}, body)
	if err != nil {
		return nil, fmt.Errorf("gateway request failed: %w", err)
	}

	result["_gateway_status"] = statusCode
	result["_gateway_port"] = gatewayPort

	// Build curl command for debugging。
	// Security: the real token must never be returned to the frontend (it could leak via screenshots/copy), so an environment variable placeholder is used uniformly.
	// Users can export a variable with the same name in their own terminal to reproduce.
	result["_curl_command"] = buildCurlCommand(targetURL,
		[]string{curlLocalTokenAuthHeader},
		string(body))

	return result, nil
}

// curlChannelKeyAuthHeader is the upstream channel key placeholder used when Playground returns a curl command.
// The real channel key / local token stays in-process only and never appears in any returned data.
const curlChannelKeyAuthHeader = "Authorization: Bearer $SEASAGI_CHANNEL_KEY"

// curlLocalTokenAuthHeader is the token placeholder used when calling the local gateway (CL-S2).
const curlLocalTokenAuthHeader = "Authorization: Bearer $SEASAGI_LOCAL_TOKEN"

// curlPlatformTokenAuthHeader is the placeholder for the cloud platform token used when calling the enterprise relay.
const curlPlatformTokenAuthHeader = "Authorization: Bearer $SEASAGI_PLATFORM_TOKEN"

// curlGrantIDHeader is the placeholder for the token-market grant id; the real id stays in the response only.
const curlGrantIDHeader = "X-Grant-Id: $SEASAGI_GRANT_ID"

func buildCurlCommand(url string, headers []string, bodyJSON string) string {
	escapedBody := strings.ReplaceAll(bodyJSON, "'", "'\\''")
	var b strings.Builder
	fmt.Fprintf(&b, "curl -X POST '%s' \\\n  -H 'Content-Type: application/json'", url)
	for _, h := range headers {
		fmt.Fprintf(&b, " \\\n  -H '%s'", strings.ReplaceAll(h, "'", "'\\''"))
	}
	fmt.Fprintf(&b, " \\\n  -d '%s'", escapedBody)
	return b.String()
}

func (a *App) ChatCompletionForChannel(channelID string, messages []map[string]any, model string) (map[string]any, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return nil, fmt.Errorf("channel not found: %s", channelID)
	}

	apiKey := channelAPIKey(ch)
	if apiKey == "" {
		return nil, fmt.Errorf("no API key configured for channel %s", channelID)
	}
	// 直连只实现了 OpenAI Chat 线协议；Anthropic/Gemini 直连会得到 404 而让用户一头雾水，这里直接说明原因。
	if proto := wireProtocolForChannel(ch); proto != "openai-chat" {
		return nil, fmt.Errorf("channel %s speaks %s protocol; direct testing supports OpenAI Chat only — switch the channel selector to auto (gateway routing)", channelID, proto)
	}

	body, err := json.Marshal(map[string]any{
		"model":    model,
		"messages": messages,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	baseURL := strings.TrimRight(ch.BaseURL, "/")
	targetURL := baseURL + "/chat/completions"
	if err := validateChannelURL(targetURL); err != nil {
		return nil, err
	}

	result, statusCode, err := playgroundPost(a.ctx, targetURL, map[string]string{
		"Authorization": "Bearer " + apiKey,
	}, body)
	if err != nil {
		return nil, fmt.Errorf("channel request failed: %w", err)
	}

	result["_channel_id"] = channelID
	result["_channel_name"] = ch.DisplayName
	result["_status_code"] = statusCode

	// Build curl command for debugging。
	// Security: the upstream channel key must never appear in returned content (it would leak via Playground screenshots/logs),
	// so only the environment variable placeholder is returned.
	result["_curl_command"] = buildCurlCommand(targetURL,
		[]string{curlChannelKeyAuthHeader},
		string(body))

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

	targetURL := fmt.Sprintf("http://127.0.0.1:%d/v1/images/generations", gatewayPort)
	result, statusCode, err := playgroundPost(a.ctx, targetURL, map[string]string{
		"Authorization": "Bearer " + token,
	}, bodyBytes)
	if err != nil {
		return nil, fmt.Errorf("gateway request failed: %w", err)
	}

	result["_gateway_status"] = statusCode
	result["_gateway_port"] = gatewayPort
	// Security: the local gateway token must likewise never be returned to the frontend; only environment-variable placeholders are provided (CL-S2).
	result["_curl_command"] = buildCurlCommand(targetURL,
		[]string{curlLocalTokenAuthHeader},
		string(bodyBytes))

	return result, nil
}

func (a *App) ImageGenerationForChannel(channelID string, prompt string, model string, params map[string]any) (map[string]any, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return nil, fmt.Errorf("channel not found: %s", channelID)
	}

	apiKey := channelAPIKey(ch)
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
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	baseURL := strings.TrimRight(ch.BaseURL, "/")
	targetURL := baseURL + "/images/generations"
	if err := validateChannelURL(targetURL); err != nil {
		return nil, err
	}

	result, statusCode, err := playgroundPost(a.ctx, targetURL, map[string]string{
		"Authorization": "Bearer " + apiKey,
	}, bodyBytes)
	if err != nil {
		return nil, fmt.Errorf("channel request failed: %w", err)
	}

	result["_channel_id"] = channelID
	result["_channel_name"] = ch.DisplayName
	result["_status_code"] = statusCode
	// Security: upstream channel keys must not be returned to the frontend (leak via screenshots/logs); only environment-variable placeholders are provided (CL-S2).
	result["_curl_command"] = buildCurlCommand(targetURL,
		[]string{curlChannelKeyAuthHeader},
		string(bodyBytes))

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

	targetURL := fmt.Sprintf("http://127.0.0.1:%d/v1/videos/generations", gatewayPort)
	result, statusCode, err := playgroundPost(a.ctx, targetURL, map[string]string{
		"Authorization": "Bearer " + token,
	}, bodyBytes)
	if err != nil {
		return nil, fmt.Errorf("gateway request failed: %w", err)
	}

	result["_gateway_status"] = statusCode
	result["_gateway_port"] = gatewayPort
	// Security: the local gateway token must likewise never be returned to the frontend; only environment-variable placeholders are provided (CL-S2).
	result["_curl_command"] = buildCurlCommand(targetURL,
		[]string{curlLocalTokenAuthHeader},
		string(bodyBytes))

	return result, nil
}

func (a *App) VideoGenerationForChannel(channelID string, prompt string, model string, params map[string]any) (map[string]any, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return nil, fmt.Errorf("channel not found: %s", channelID)
	}

	apiKey := channelAPIKey(ch)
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
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	baseURL := strings.TrimRight(ch.BaseURL, "/")
	targetURL := baseURL + "/videos/generations"
	if err := validateChannelURL(targetURL); err != nil {
		return nil, err
	}

	result, statusCode, err := playgroundPost(a.ctx, targetURL, map[string]string{
		"Authorization": "Bearer " + apiKey,
	}, bodyBytes)
	if err != nil {
		return nil, fmt.Errorf("channel request failed: %w", err)
	}

	result["_channel_id"] = channelID
	result["_channel_name"] = ch.DisplayName
	result["_status_code"] = statusCode
	// Security: upstream channel keys must not be returned to the frontend (leak via screenshots/logs); only environment-variable placeholders are provided (CL-S2).
	result["_curl_command"] = buildCurlCommand(targetURL,
		[]string{curlChannelKeyAuthHeader},
		string(bodyBytes))

	return result, nil
}
