package providers

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
	tlsfp "github.com/SeasAGI/SeasAGI-Client/internal/tls"
	"github.com/SeasAGI/SeasAGI-Client/internal/urlguard"
)

// newSharedTransport builds the shared outbound connection pool (plain Go default TLS behavior when fingerprinting is off).
func newSharedTransport() *http.Transport {
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          128,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: 120 * time.Second,
	}
}

// transportHolder lets the outbound Transport be hot-swapped at runtime (when switching TLS fingerprint profiles)
// while keeping existing clients such as sharedHTTPClient/metadataHTTPClient pointing at the same reference.
// http.Transport keeps an internal connection pool, so replacing a global variable directly would race with in-flight requests.
type transportHolder struct {
	current atomic.Pointer[http.Transport]
}

func (h *transportHolder) RoundTrip(req *http.Request) (*http.Response, error) {
	// Stamp the gateway hop marker on a clone (PX-15): if this
	// request ever loops back into this same gateway process, the
	// inbound loop gate recognizes its own instance id and
	// rejects it instead of proxying forever.
	clone := req.Clone(req.Context())
	if clone.Header == nil {
		clone.Header = make(http.Header)
	}
	stampHopHeader(clone)
	return h.current.Load().RoundTrip(clone)
}

// sharedTransportSwitch is the swappable Transport shared by all outbound requests.
var sharedTransportSwitch = func() *transportHolder {
	h := &transportHolder{}
	h.current.Store(newSharedTransport())
	return h
}()

// SetTLSFingerprint rebuilds the outbound Transport for the given profile and hot-swaps it.
// An empty profile restores the Go default TLS configuration. It returns false if the profile is unknown.
//
// Note: the Go standard library cannot disguise the TLS 1.3 extension order (full JA3/JA4 spoofing requires uTLS);
// this implementation affects the TLS 1.2 CipherSuites order, version range, and ALPN, which lowers the chance of some
// servers recognizing Go's default handshake, but it is not a complete browser fingerprint.
func SetTLSFingerprint(profile string) bool {
	transport := newSharedTransport()
	switch profile {
	case "":
		// Go default
	case tlsfp.Chrome124.Name:
		transport.TLSClientConfig = tlsConfigFromProfile(tlsfp.Chrome124)
	case tlsfp.Firefox120.Name:
		transport.TLSClientConfig = tlsConfigFromProfile(tlsfp.Firefox120)
	default:
		return false
	}
	if old := sharedTransportSwitch.current.Swap(transport); old != nil {
		old.CloseIdleConnections()
	}
	return true
}

// tlsConfigFromProfile converts a fingerprint profile into a crypto/tls configuration.
func tlsConfigFromProfile(profile tlsfp.FingerprintProfile) *tls.Config {
	return &tls.Config{
		MinVersion:   profile.ClientSpec.MinVersion,
		MaxVersion:   profile.ClientSpec.MaxVersion,
		CipherSuites: profile.ClientSpec.CipherSuites,
	}
}

// sharedHTTPClient is used for chat/completion requests (including streaming); timeouts are controlled by ctx and the Transport.
var sharedHTTPClient = &http.Client{Transport: sharedTransportSwitch, CheckRedirect: secureRedirectPolicy}

// metadataHTTPClient is used for short requests such as model listing, keeping an overall timeout.
var metadataHTTPClient = &http.Client{Transport: sharedTransportSwitch, Timeout: 30 * time.Second, CheckRedirect: secureRedirectPolicy}

// NewOutboundHTTPClient returns a client on the shared outbound Transport
// (environment proxy, active TLS fingerprint profile) with the unified secure
// redirect policy, for auxiliary fetches such as the model price sync. A zero
// timeout leaves the deadline to the request context.
func NewOutboundHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: sharedTransportSwitch, Timeout: timeout, CheckRedirect: secureRedirectPolicy}
}

// SharedHTTPClient returns the shared outbound client (hop-stamped
// transport, unified redirect policy) for gateway-side callers
// that cannot go through an executor — e.g. the multipart audio
// path. New ad-hoc clients bypass the hop marker, so gateway
// egress must come from here or from an executor.
func SharedHTTPClient() *http.Client { return sharedHTTPClient }

// SharedTransport returns the shared (hop-stamping) transport for
// callers that need their own client settings (timeouts) but must
// keep the hop marker and connection pool.
func SharedTransport() http.RoundTripper { return sharedTransportSwitch }

// SecureRedirectPolicyFunc exposes the unified outbound redirect
// policy for clients built outside this package.
func SecureRedirectPolicyFunc(req *http.Request, via []*http.Request) error {
	return secureRedirectPolicy(req, via)
}

// secureRedirectPolicy is the unified outbound redirect policy: strip credentials on cross-host redirects and forbid https downgrades (CL-S10).
func secureRedirectPolicy(req *http.Request, via []*http.Request) error {
	return urlguard.SecureRedirect(req, via)
}

type ProviderConfig struct {
	ChannelType  string
	ProviderType string
	BaseURL      string
	APIKey       string
	// CredentialMode records how APIKey was resolved for this call:
	// CredentialModeOAuth when it is a subscription OAuth access
	// token, CredentialModeAPIKey for a plain API key, "" when the
	// caller did not say. Subscription endpoints (Claude, Codex,
	// Gemini Code Assist, Antigravity) speak different wire formats
	// per mode, so executors branch on it.
	CredentialMode         string
	PlatformToken          string
	ProviderSpecificConfig map[string]string
}

type UpstreamRequest struct {
	Model    string
	Messages []map[string]any
	Stream   bool
	Extra    map[string]any
}

type UpstreamResponse struct {
	Status  int
	Headers http.Header
	Body    io.ReadCloser
}

type ModelInfo struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

type ProviderError struct {
	Type       string
	Message    string
	StatusCode int
	Retryable  bool
}

func (e *ProviderError) Error() string {
	return e.Message
}

type ProviderAdapter interface {
	Name() string
	ChatCompletions(ctx context.Context, config *ProviderConfig, req *UpstreamRequest) (*UpstreamResponse, error)
	ListModels(ctx context.Context, config *ProviderConfig) ([]ModelInfo, error)
	GenericPost(ctx context.Context, config *ProviderConfig, path string, body []byte) (*UpstreamResponse, error)
}

func GetAdapter(providerType string) ProviderAdapter {
	return ResolveExecutor(&ProviderConfig{ProviderType: providerType})
}

func ResolveExecutor(config *ProviderConfig) ProviderAdapter {
	if config == nil {
		return &OpenAIExecutor{}
	}
	if config.ChannelType == "platform" {
		return &PlatformExecutor{}
	}

	if adapter := ResolveFromRegistry(config.ProviderType); adapter != nil {
		return adapter
	}

	if looksLikeAzure(config) {
		return &AzureOpenAIExecutor{}
	}
	if looksLikeAnthropic(config) {
		return &AnthropicExecutor{}
	}
	return &OpenAIExecutor{}
}

type OpenAIExecutor struct{}

type PlatformExecutor struct{}

type AzureOpenAIExecutor struct{}

type AnthropicExecutor struct{}

func (a *OpenAIExecutor) Name() string {
	return "openai"
}

func (a *OpenAIExecutor) ChatCompletions(ctx context.Context, config *ProviderConfig, req *UpstreamRequest) (*UpstreamResponse, error) {
	client := sharedHTTPClient

	// Antigravity channels created as OpenAI-compatible land here;
	// their calls belong on the Code Assist host. This check runs
	// first: its identification is positive (vendor stamp or a
	// stored project id), while the Codex fallback below also
	// matches OpenAI-shaped OAuth channels.
	if isCloudCodeSubscriptionChannel(config) {
		return cloudCodeChatCompletions(ctx, config, req)
	}

	// Codex subscription tokens only work against the ChatGPT
	// backend in Responses format; see codex_oauth_adapter.go.
	// API-key channels fall through to the plain path unchanged.
	if isCodexSubscriptionChannel(config) {
		return codexChatCompletions(ctx, config, req)
	}

	body := map[string]any{
		"model":    req.Model,
		"messages": req.Messages,
		"stream":   req.Stream,
	}
	for k, v := range req.Extra {
		body[k] = v
	}

	bodyReader, contentType, err := encodeJSONBody(body)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, apiPath(config.BaseURL, "/chat/completions"), bodyReader)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", contentType)
	applyStandardAuth(httpReq, config.APIKey)

	if org, ok := config.ProviderSpecificConfig["organization"]; ok {
		httpReq.Header.Set("Openai-Organization", org)
	}
	forwardProviderHeaders(httpReq, config.ProviderSpecificConfig, "header.")

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, classifyError(err)
	}

	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		return nil, classifyStatusError(resp.StatusCode, resp.Body)
	}

	return &UpstreamResponse{
		Status:  resp.StatusCode,
		Headers: resp.Header,
		Body:    resp.Body,
	}, nil
}

func (a *OpenAIExecutor) ListModels(ctx context.Context, config *ProviderConfig) ([]ModelInfo, error) {
	client := metadataHTTPClient
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiPath(config.BaseURL, "/models"), nil)
	if err != nil {
		return nil, err
	}
	applyStandardAuth(req, config.APIKey)
	forwardProviderHeaders(req, config.ProviderSpecificConfig, "header.")

	resp, err := client.Do(req)
	if err != nil {
		return nil, classifyError(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, classifyStatusError(resp.StatusCode, resp.Body)
	}

	var payload struct {
		Data []ModelInfo `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	return payload.Data, nil
}

func (a *PlatformExecutor) Name() string {
	return "platform"
}

func (a *PlatformExecutor) ChatCompletions(ctx context.Context, config *ProviderConfig, req *UpstreamRequest) (*UpstreamResponse, error) {
	client := sharedHTTPClient
	body := map[string]any{
		"model":    req.Model,
		"messages": req.Messages,
		"stream":   req.Stream,
	}
	for k, v := range req.Extra {
		body[k] = v
	}

	bodyReader, contentType, err := encodeJSONBody(body)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, joinURL(config.BaseURL, "/chat/completions"), bodyReader)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", contentType)
	applyStandardAuth(httpReq, config.PlatformToken)
	if req.Stream {
		httpReq.Header.Set("Accept", "text/event-stream")
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, classifyError(err)
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		return nil, classifyStatusError(resp.StatusCode, resp.Body)
	}

	return &UpstreamResponse{
		Status:  resp.StatusCode,
		Headers: resp.Header,
		Body:    resp.Body,
	}, nil
}

func (a *PlatformExecutor) ListModels(ctx context.Context, config *ProviderConfig) ([]ModelInfo, error) {
	client := metadataHTTPClient
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, joinURL(config.BaseURL, "/models"), nil)
	if err != nil {
		return nil, err
	}
	applyStandardAuth(req, config.PlatformToken)

	resp, err := client.Do(req)
	if err != nil {
		return nil, classifyError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, classifyStatusError(resp.StatusCode, resp.Body)
	}

	var payload struct {
		Data []ModelInfo `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	return payload.Data, nil
}

func (a *AzureOpenAIExecutor) Name() string {
	return "azure-openai"
}

func (a *AzureOpenAIExecutor) ChatCompletions(ctx context.Context, config *ProviderConfig, req *UpstreamRequest) (*UpstreamResponse, error) {
	deployment := strings.TrimSpace(config.ProviderSpecificConfig["deployment_name"])
	if deployment == "" {
		return nil, &ProviderError{Type: "configuration_error", Message: "azure deployment_name is required"}
	}

	client := sharedHTTPClient
	body := map[string]any{
		"messages": req.Messages,
		"stream":   req.Stream,
	}
	for k, v := range req.Extra {
		body[k] = v
	}

	bodyReader, contentType, err := encodeJSONBody(body)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, buildAzureChatURL(config.BaseURL, deployment, config.ProviderSpecificConfig["api_version"]), bodyReader)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", contentType)
	if config.APIKey != "" {
		httpReq.Header.Set("api-key", config.APIKey)
	}
	forwardProviderHeaders(httpReq, config.ProviderSpecificConfig, "header.")

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, classifyError(err)
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		return nil, classifyStatusError(resp.StatusCode, resp.Body)
	}

	return &UpstreamResponse{
		Status:  resp.StatusCode,
		Headers: resp.Header,
		Body:    resp.Body,
	}, nil
}

func (a *AzureOpenAIExecutor) ListModels(_ context.Context, config *ProviderConfig) ([]ModelInfo, error) {
	deployment := strings.TrimSpace(config.ProviderSpecificConfig["deployment_name"])
	if deployment == "" {
		return nil, &ProviderError{Type: "configuration_error", Message: "azure deployment_name is required"}
	}
	return []ModelInfo{
		{
			ID:      deployment,
			Object:  "model",
			Created: time.Now().Unix(),
			OwnedBy: "azure-openai",
		},
	}, nil
}

// Claude Code subscription (OAuth) traffic has to look like the
// official CLI, or Anthropic treats the request as a third-party
// app and bills it against "extra usage" instead of the plan (the
// beta set is the tell: it is what the real CLI sends). The values
// below mirror verified Claude Code traffic (cross-checked against
// the sub2api gateway sources on 2026-12-20).
const (
	claudeCodeBetaWithTools  = "claude-code-20250219,oauth-2025-04-20,interleaved-thinking-2025-05-14,fine-grained-tool-streaming-2025-05-14"
	claudeCodeBetaNoTools    = "claude-code-20250219,oauth-2025-04-20,interleaved-thinking-2025-05-14"
	claudeCodeIdentityPrompt = "You are Claude Code, Anthropic's official CLI for Claude."
	// The version only needs the official shape (claude-cli/x.y.z);
	// bump it when the published CLI moves.
	claudeCodeUserAgent = "claude-cli/2.1.0 (external, cli)"
)

// claudeOAuthMode reports whether this call carries a Claude
// subscription OAuth access token rather than an API key.
func claudeOAuthMode(config *ProviderConfig) bool {
	return config != nil && config.CredentialMode == CredentialModeOAuth
}

func (a *AnthropicExecutor) Name() string {
	return "anthropic"
}

func (a *AnthropicExecutor) ChatCompletions(ctx context.Context, config *ProviderConfig, req *UpstreamRequest) (*UpstreamResponse, error) {
	client := sharedHTTPClient

	body := map[string]any{
		"model":      req.Model,
		"messages":   protocol.ToAnthropicMessages(req.Messages),
		"stream":     req.Stream,
		"max_tokens": anthropicMaxTokens(req.Extra),
	}
	systemPrompt := extractSystemPrompt(req.Messages)
	if claudeOAuthMode(config) {
		// The upstream checks that the first system block is the
		// Claude Code identity; the caller's own system prompt
		// follows as the second block.
		blocks := []any{map[string]any{"type": "text", "text": claudeCodeIdentityPrompt}}
		if systemPrompt != "" {
			blocks = append(blocks, map[string]any{"type": "text", "text": systemPrompt})
		}
		body["system"] = blocks
	} else if systemPrompt != "" {
		body["system"] = systemPrompt
	}

	for k, v := range req.Extra {
		if _, blocked := anthropicBlockedFields[k]; blocked {
			continue
		}
		switch k {
		case "tools":
			// OpenAI function tool definition → Anthropic tools (input_schema wrapper)
			body[k] = toAnthropicTools(v)
			continue
		case "tool_choice":
			// OpenAI tool_choice → Anthropic tool_choice
			body[k] = toAnthropicToolChoice(v)
			continue
		}
		body[k] = v
	}

	bodyReader, contentType, err := encodeJSONBody(body)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, joinURL(config.BaseURL, "/v1/messages"), bodyReader)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", contentType)
	httpReq.Header.Set("anthropic-version", anthropicVersion(config))
	if claudeOAuthMode(config) {
		// OAuth access tokens authenticate with Bearer only (no
		// x-api-key), plus the Claude Code header set.
		httpReq.Header.Set("Authorization", "Bearer "+config.APIKey)
		beta := claudeCodeBetaNoTools
		if _, hasTools := body["tools"]; hasTools {
			beta = claudeCodeBetaWithTools
		}
		httpReq.Header.Set("anthropic-beta", beta)
		httpReq.Header.Set("User-Agent", claudeCodeUserAgent)
		httpReq.Header.Set("x-app", "cli")
	} else if config.APIKey != "" {
		httpReq.Header.Set("x-api-key", config.APIKey)
		httpReq.Header.Set("Authorization", "Bearer "+config.APIKey)
	}
	forwardProviderHeaders(httpReq, config.ProviderSpecificConfig, "header.")

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, classifyError(err)
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		return nil, classifyStatusError(resp.StatusCode, resp.Body)
	}

	if req.Stream {
		body, headers := translateAnthropicStream(resp.Body, req.Model)
		return &UpstreamResponse{
			Status:  http.StatusOK,
			Headers: headers,
			Body:    body,
		}, nil
	}

	translatedBody, headers, err := translateAnthropicResponse(resp.Body, req.Model)
	if err != nil {
		resp.Body.Close()
		return nil, err
	}
	resp.Body.Close()

	return &UpstreamResponse{
		Status:  http.StatusOK,
		Headers: headers,
		Body:    translatedBody,
	}, nil
}

func (a *AnthropicExecutor) ListModels(ctx context.Context, config *ProviderConfig) ([]ModelInfo, error) {
	client := metadataHTTPClient
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, joinURL(config.BaseURL, "/v1/models"), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("anthropic-version", anthropicVersion(config))
	if claudeOAuthMode(config) {
		req.Header.Set("Authorization", "Bearer "+config.APIKey)
		req.Header.Set("anthropic-beta", claudeCodeBetaNoTools)
		req.Header.Set("User-Agent", claudeCodeUserAgent)
		req.Header.Set("x-app", "cli")
	} else if config.APIKey != "" {
		req.Header.Set("x-api-key", config.APIKey)
		req.Header.Set("Authorization", "Bearer "+config.APIKey)
	}
	forwardProviderHeaders(req, config.ProviderSpecificConfig, "header.")

	resp, err := client.Do(req)
	if err != nil {
		return nil, classifyError(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, classifyStatusError(resp.StatusCode, resp.Body)
	}

	var payload struct {
		Data []ModelInfo `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err == nil && len(payload.Data) > 0 {
		return payload.Data, nil
	}

	return []ModelInfo{}, nil
}

func encodeJSONBody(body any) (io.Reader, string, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, "", err
	}
	return bytes.NewReader(data), "application/json", nil
}

// classifyError wraps a transport failure (DNS, dial, TLS, reset, timeout) as a retryable
// network_error. A caller cancellation is not retryable: the client is gone, so no other
// candidate should be tried on its behalf.
func classifyError(err error) *ProviderError {
	if errors.Is(err, context.Canceled) {
		return &ProviderError{Type: "canceled", Message: err.Error(), Retryable: false}
	}
	return &ProviderError{Type: "network_error", Message: err.Error(), Retryable: true}
}

func classifyStatusError(status int, body io.ReadCloser) *ProviderError {
	data, _ := io.ReadAll(body)
	message := string(bytes.TrimSpace(data))
	if message == "" {
		message = fmt.Sprintf("upstream returned status %d", status)
	}
	return &ProviderError{
		Type:       "upstream_error",
		Message:    message,
		StatusCode: status,
		Retryable:  isRetryableStatus(status),
	}
}

func isRetryableStatus(status int) bool {
	switch status {
	case http.StatusRequestTimeout,
		http.StatusTooManyRequests,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return status >= 500
	}
}

func applyStandardAuth(req *http.Request, token string) {
	if token == "" {
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
}

func forwardProviderHeaders(req *http.Request, config map[string]string, prefix string) {
	for key, value := range config {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		headerName := strings.TrimPrefix(key, prefix)
		if headerName == "" || value == "" {
			continue
		}
		req.Header.Set(headerName, value)
	}
}

func joinURL(baseURL, suffix string) string {
	return strings.TrimRight(baseURL, "/") + suffix
}

// apiPath builds an OpenAI-compatible path depending on whether base_url already includes a version segment.
// The base_url of free channels (Groq/OpenRouter/Gemini OpenAI-compatible endpoints, etc.) usually already ends in /v1;
// unconditionally prepending another /v1 would produce /v1/v1/chat/completions and return 404.
func apiPath(baseURL, path string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, "/v1") ||
		strings.HasSuffix(lower, "/v1beta/openai") ||
		strings.HasSuffix(lower, "/openai") {
		return joinURL(base, path)
	}
	return joinURL(base, "/v1"+path)
}

func looksLikeAzure(config *ProviderConfig) bool {
	if config == nil {
		return false
	}
	if strings.EqualFold(config.ProviderType, "azure-openai") {
		return true
	}
	return strings.TrimSpace(config.ProviderSpecificConfig["deployment_name"]) != ""
}

func looksLikeAnthropic(config *ProviderConfig) bool {
	if config == nil {
		return false
	}
	if strings.EqualFold(config.ProviderType, "anthropic") {
		return true
	}
	return strings.EqualFold(config.ProviderSpecificConfig["protocol"], "anthropic")
}

func buildAzureChatURL(baseURL, deployment, apiVersion string) string {
	normalizedBase := strings.TrimRight(baseURL, "/")
	if apiVersion == "" {
		apiVersion = "2024-02-01"
	}
	return fmt.Sprintf("%s/openai/deployments/%s/chat/completions?api-version=%s",
		normalizedBase,
		url.PathEscape(deployment),
		url.QueryEscape(apiVersion),
	)
}

var anthropicBlockedFields = map[string]struct{}{
	"messages": {},
	"model":    {},
	"stream":   {},
	// The executor derives system from the messages (and, in
	// OAuth mode, prepends the Claude Code identity block); a
	// stray top-level system extra must not overwrite it.
	"system": {},
}

func anthropicVersion(config *ProviderConfig) string {
	if config == nil {
		return "2023-06-01"
	}
	if version := strings.TrimSpace(config.ProviderSpecificConfig["anthropic_version"]); version != "" {
		return version
	}
	return "2023-06-01"
}

func anthropicMaxTokens(extra map[string]any) int {
	if extra == nil {
		return 4096
	}
	switch value := extra["max_tokens"].(type) {
	case float64:
		if value > 0 {
			return int(value)
		}
	case int:
		if value > 0 {
			return value
		}
	}
	return 4096
}

func extractSystemPrompt(messages []map[string]any) string {
	var systems []string
	for _, message := range messages {
		role, _ := message["role"].(string)
		if role != "system" {
			continue
		}
		switch content := message["content"].(type) {
		case string:
			if text := strings.TrimSpace(content); text != "" {
				systems = append(systems, text)
			}
		case []any:
			// OpenAI also allows system content as a chunked array of [{type:text,text:...}].
			for _, raw := range content {
				if part, ok := raw.(map[string]any); ok {
					if text, ok := part["text"].(string); ok {
						if trimmed := strings.TrimSpace(text); trimmed != "" {
							systems = append(systems, trimmed)
						}
					}
				}
			}
		}
	}
	return strings.Join(systems, "\n\n")
}

// translateAnthropicResponse 把 Anthropic 非流式响应翻译为 OpenAI 格式（实现位于 protocol 包）。
func translateAnthropicResponse(body io.ReadCloser, model string) (io.ReadCloser, http.Header, error) {
	data, err := protocol.AnthropicResponseToOpenAI(body, model)
	if err != nil {
		return nil, nil, err
	}
	headers := make(http.Header)
	headers.Set("Content-Type", "application/json")
	return io.NopCloser(bytes.NewReader(data)), headers, nil
}

// chatUsage builds an OpenAI-style usage. estimated indicates that the token counts were locally estimated.
func chatUsage(inputTokens, outputTokens int, estimated bool) map[string]any {
	return protocol.ChatUsage(inputTokens, outputTokens, estimated)
}

// translateAnthropicStream 把 Anthropic SSE 流翻译为 OpenAI SSE 流（实现位于 protocol 包）。
func translateAnthropicStream(body io.ReadCloser, model string) (io.ReadCloser, http.Header) {
	headers := make(http.Header)
	headers.Set("Content-Type", "text/event-stream")
	headers.Set("Cache-Control", "no-cache")
	headers.Set("Connection", "keep-alive")
	return protocol.AnthropicStreamToOpenAI(body, model), headers
}

// toAnthropicTools converts OpenAI tools definitions into Anthropic tools format.
// Definitions already in Anthropic format (with input_schema) are kept as-is.
func toAnthropicTools(raw any) any {
	list, ok := raw.([]any)
	if !ok {
		if typed, ok := raw.([]map[string]any); ok {
			list = make([]any, 0, len(typed))
			for _, item := range typed {
				list = append(list, item)
			}
		} else {
			return raw
		}
	}

	result := make([]map[string]any, 0, len(list))
	for _, item := range list {
		tool, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if _, hasInputSchema := tool["input_schema"]; hasInputSchema {
			result = append(result, tool)
			continue
		}
		fn, ok := tool["function"].(map[string]any)
		if !ok {
			result = append(result, tool)
			continue
		}
		converted := map[string]any{}
		if name, ok := fn["name"].(string); ok {
			converted["name"] = name
		}
		if desc, ok := fn["description"].(string); ok && desc != "" {
			converted["description"] = desc
		}
		if params, ok := fn["parameters"].(map[string]any); ok {
			converted["input_schema"] = params
		} else {
			converted["input_schema"] = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		result = append(result, converted)
	}
	return result
}

// toAnthropicToolChoice maps OpenAI tool_choice semantics to Anthropic tool_choice.
func toAnthropicToolChoice(raw any) any {
	switch choice := raw.(type) {
	case string:
		switch choice {
		case "required":
			return map[string]any{"type": "any"}
		case "none":
			return map[string]any{"type": "none"}
		default:
			return map[string]any{"type": "auto"}
		}
	case map[string]any:
		if fn, ok := choice["function"].(map[string]any); ok {
			if name, ok := fn["name"].(string); ok && name != "" {
				return map[string]any{"type": "tool", "name": name}
			}
		}
		if t, ok := choice["type"].(string); ok {
			switch t {
			case "any", "auto", "none", "tool":
				return choice
			}
		}
	}
	return raw
}

func writeSSEChunk(w io.Writer, payload map[string]any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", data)
	return err
}

func (a *OpenAIExecutor) GenericPost(ctx context.Context, config *ProviderConfig, path string, body []byte) (*UpstreamResponse, error) {
	return genericPostImpl(ctx, config, path, body, config.APIKey)
}

func (a *PlatformExecutor) GenericPost(ctx context.Context, config *ProviderConfig, path string, body []byte) (*UpstreamResponse, error) {
	return genericPostImpl(ctx, config, path, body, config.PlatformToken)
}

func (a *AzureOpenAIExecutor) GenericPost(ctx context.Context, config *ProviderConfig, path string, body []byte) (*UpstreamResponse, error) {
	return genericPostImpl(ctx, config, path, body, config.APIKey)
}

func (a *AnthropicExecutor) GenericPost(ctx context.Context, config *ProviderConfig, path string, body []byte) (*UpstreamResponse, error) {
	return genericPostImpl(ctx, config, path, body, config.APIKey)
}

func genericPostImpl(ctx context.Context, config *ProviderConfig, path string, body []byte, authToken string) (*UpstreamResponse, error) {
	client := sharedHTTPClient
	baseURL := config.BaseURL
	if baseURL == "" {
		baseURL = "https://api.openai.com"
	}
	url := joinURL(baseURL, path)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if authToken != "" {
		httpReq.Header.Set("Authorization", "Bearer "+authToken)
	}
	forwardProviderHeaders(httpReq, config.ProviderSpecificConfig, "header.")

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, classifyError(err)
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		return nil, classifyStatusError(resp.StatusCode, resp.Body)
	}

	return &UpstreamResponse{
		Status:  resp.StatusCode,
		Headers: resp.Header,
		Body:    resp.Body,
	}, nil
}
