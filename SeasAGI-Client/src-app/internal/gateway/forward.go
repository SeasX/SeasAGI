package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/keychain"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
	"github.com/SeasAGI/SeasAGI-Client/internal/routing"
)

// channelKeyProvider reads the channel key; extracted as a package-level variable for test injection, with the default implementation unchanged.
var channelKeyProvider = keychain.GetChannelKey

// grantClient returns the Grant relay HTTP client (initialized during construction; once is a fallback for test literals).
func (s *Service) grantClient() *http.Client {
	s.grantHTTPClientOnce.Do(func() {
		if s.grantHTTPClient == nil {
			s.grantHTTPClient = &http.Client{Timeout: 300 * time.Second}
		}
	})
	return s.grantHTTPClient
}

// forwardRequest tries each candidate step in order.
// When consecutive candidates share the same StepRole, they are treated as step-internal fallbacks.
// Request constraints (max_price, max_latency_ms, data_policy) are checked before sending.
func (s *Service) forwardRequest(ctx context.Context, candidates []routing.PlanStep, req *protocol.CanonicalRequest, sessionKey string) (*http.Response, *routing.PlanStep, []logs.RouteStep, error) {
	var lastErr error
	attempts := make([]logs.RouteStep, 0, len(candidates))
	classifier := providers.NewErrorClassifier()
	optCfg := s.configSvc.GetOptimizationConfig()

	if optCfg.StickyEnabled {
		candidates = s.resolver.ReorderBySession(candidates, sessionKey)
	}

	healthyCandidates := make([]routing.PlanStep, 0, len(candidates))
	if optCfg.HealthCheckEnabled {
		for _, step := range candidates {
			if step.Channel.HealthStatus == "unhealthy" {
				continue
			}
			healthyCandidates = append(healthyCandidates, step)
		}
		if len(healthyCandidates) == 0 {
			healthyCandidates = candidates
		}
	} else {
		healthyCandidates = candidates
	}

	var sorted []routing.PlanStep
	// BYOK: enterprise channels first, then platform channels (double-layer fallback)
	enterpriseFirst := make([]routing.PlanStep, 0, len(healthyCandidates))
	platformFallback := make([]routing.PlanStep, 0, len(healthyCandidates))
	for _, step := range healthyCandidates {
		if step.Channel.Source == "enterprise" {
			enterpriseFirst = append(enterpriseFirst, step)
		} else {
			platformFallback = append(platformFallback, step)
		}
	}
	sorted = append(enterpriseFirst, platformFallback...)

	if optCfg.PenaltyEnabled {
		sorted = s.sortCandidatesByPenalty(sorted)
	}

	// Track step roles for within-step fallback detection
	var prevStepRole string
	for _, step := range sorted {
		attempt := logs.RouteStep{
			ChannelID:     step.Channel.ChannelID,
			UpstreamModel: step.UpstreamModel,
			StepRole:      step.StepRole,
			WithinStep:    step.StepRole != "" && step.StepRole == prevStepRole,
		}
		prevStepRole = step.StepRole

		// Time each attempt uniformly: whether success, breaker open, config error, or concurrency limit, record this attempt's duration.
		stepStart := time.Now()
		recordAttempt := func() {
			attempt.LatencyMs = time.Since(stepStart).Milliseconds()
			attempts = append(attempts, attempt)
		}

		cb := s.getCircuitBreaker(step.Channel.ChannelID)
		if !cb.Allow() {
			attempt.Status = "circuit_open"
			attempt.Error = "circuit breaker is open"
			recordAttempt()
			lastErr = fmt.Errorf("circuit breaker open for channel %s", step.Channel.ChannelID)
			continue
		}

		providerCfg, err := s.providerConfigForChannel(step.Channel)
		if err != nil {
			attempt.Status = "configuration_error"
			attempt.Error = err.Error()
			recordAttempt()
			lastErr = err
			continue
		}

		// Multi-key rotation: try multiple keys in sequence within one candidate channel. Keys on cooldown (equivalent to "blocked")
		// are skipped, and keys that fail auth / hit rate limits are put on cooldown -- avoiding always using keys[0] and avoiding
		// skipping the whole channel because of a single bad key.
		keyCandidates := step.Channel.APIKeys
		rotateKeys := len(keyCandidates) > 1

		// Per-channel concurrency limit (P2-23)
		if !s.concurrencyLimiter.Acquire(step.Channel.ChannelID) {
			attempt.Status = "concurrency_limit"
			attempt.Error = "channel at max concurrent requests"
			recordAttempt()
			lastErr = fmt.Errorf("channel %s at concurrency limit", step.Channel.ChannelID)
			continue
		}
		// For streaming requests the slot must be held until the response body is fully read/closed, otherwise MaxConcurrent is meaningless for streaming (CL-15).
		var releaseOnce sync.Once
		releaseSlot := func() {
			releaseOnce.Do(func() { s.concurrencyLimiter.Release(step.Channel.ChannelID) })
		}

		// The reasoning placeholder is determined per candidate channel: it does not modify the original request, so fallback to other providers is unaffected (CL-14).
		messages := req.Messages
		if protocol.NeedsReasoningContent(step.Channel.ProviderType, step.UpstreamModel) {
			messages = messagesWithReasoningPlaceholder(req.Messages)
		}

		executor := providers.ResolveExecutor(providerCfg)
		var upstreamResp *providers.UpstreamResponse
		var execErr error
		cooldownSkipped := 0

		if rotateKeys {
			rotator := s.getKeyRotator(step.Channel.ChannelID, keyCandidates)
			tried := make(map[string]bool, len(keyCandidates))
			for i := 0; i < len(keyCandidates); i++ {
				key := rotator.Next()
				if key == "" || tried[key] {
					break
				}
				tried[key] = true
				if optCfg.CooldownEnabled && s.cooldownMgr.IsOnCooldown(key) {
					cooldownSkipped++
					continue
				}
				cfg := *providerCfg
				cfg.APIKey = key
				attemptStart := time.Now()
				resp, err := executor.ChatCompletions(ctx, &cfg, &providers.UpstreamRequest{
					Model:    step.UpstreamModel,
					Messages: messages,
					Stream:   req.Stream,
					Extra:    req.Extra,
				})
				if err == nil {
					upstreamResp = resp
					execErr = nil
					routing.RecordLatency(step.Channel.ChannelID, float64(time.Since(attemptStart).Milliseconds()))
					break
				}
				execErr = err
				if optCfg.CooldownEnabled {
					if pe, ok := err.(*providers.ProviderError); ok && providers.ShouldRotateKey(pe.StatusCode) {
						s.cooldownMgr.SetCooldownWithReason(key, "key_failed")
					}
				}
			}
		} else {
			attemptStart := time.Now()
			upstreamResp, execErr = executor.ChatCompletions(ctx, providerCfg, &providers.UpstreamRequest{
				Model:    step.UpstreamModel,
				Messages: messages,
				Stream:   req.Stream,
				Extra:    req.Extra,
			})
			if execErr == nil {
				routing.RecordLatency(step.Channel.ChannelID, float64(time.Since(attemptStart).Milliseconds()))
			}
		}
		if execErr == nil {
			// ENH-10: a streaming upstream that returns 200 and then closes or errors before any
			// content is treated as a retryable failure, so the next candidate can serve the request.
			if req.Stream && upstreamResp != nil && upstreamResp.Body != nil {
				probed, probeErr := peekStreamStart(upstreamResp.Body)
				if probeErr != nil {
					execErr = preContentStreamError()
				} else {
					upstreamResp.Body = probed
				}
			}
		}
		if execErr == nil {
			cb.RecordSuccess()
			s.recordPenaltySuccess(step)
			s.resolver.RecordSessionStep(sessionKey, step)
			attempt.Status = "success"
			recordAttempt()
			body := upstreamResp.Body
			if body != nil {
				// Slot ownership is transferred to the response body: it is released only on Body.Close (or stream-end close) (CL-15).
				body = &releaseOnCloseBody{ReadCloser: body, release: releaseSlot}
			} else {
				releaseSlot()
			}
			return &http.Response{
				StatusCode: upstreamResp.Status,
				Header:     upstreamResp.Headers,
				Body:       body,
			}, &step, attempts, nil
		}
		// Failure/fallback: return the slot immediately to avoid leaking concurrency quota on the error path.
		releaseSlot()

		// The circuit breaker counts only server/network errors, avoiding a 4xx triggered by a single bad key from tripping the whole channel.
		if circuitBreakerCounts(execErr) {
			cb.RecordFailure()
		}
		errMsg := execErr.Error()
		if cooldownSkipped > 0 {
			errMsg = fmt.Sprintf("%s (%d key(s) skipped on cooldown)", errMsg, cooldownSkipped)
		}
		// The upstream error body may echo the key, so sanitize it uniformly before persisting/returning to the frontend (CL-S13).
		attempt.Error = s.sanitizeClientError(errMsg)
		lastErr = execErr

		err = execErr
		providerErr, ok := err.(*providers.ProviderError)
		if ok {
			_, retryable := classifier.Classify(providerErr.StatusCode, providerErr.Message)
			if retryable {
				attempt.Status = "retryable_failure"
				if providerErr.StatusCode == 429 && optCfg.PenaltyEnabled {
					s.recordPenaltyRateLimit(step)
				}
			} else {
				attempt.Status = "failure"
			}
			recordAttempt()
			if !retryable {
				return nil, &step, attempts, err
			}
			continue
		}

		errClass, retryable := classifier.Classify(0, err.Error())
		_ = errClass
		if retryable {
			attempt.Status = "retryable_failure"
		} else {
			attempt.Status = "failure"
		}
		recordAttempt()
		if !retryable {
			return nil, &step, attempts, err
		}
	}

	return nil, nil, attempts, lastErr
}

func (s *Service) getCircuitBreaker(channelID string) *providers.CircuitBreaker {
	s.cbMu.RLock()
	cb, exists := s.circuitBreakers[channelID]
	s.cbMu.RUnlock()
	if exists {
		return cb
	}

	s.cbMu.Lock()
	defer s.cbMu.Unlock()
	if cb, exists = s.circuitBreakers[channelID]; exists {
		return cb
	}
	cb = providers.NewCircuitBreaker(5, 30*time.Second)
	s.circuitBreakers[channelID] = cb
	return cb
}

func (s *Service) getKeyRotator(channelID string, keys []string) *providers.KeyRotator {
	s.cbMu.RLock()
	kr, exists := s.keyRotators[channelID]
	s.cbMu.RUnlock()
	if exists {
		kr.SetKeys(keys)
		return kr
	}

	s.cbMu.Lock()
	defer s.cbMu.Unlock()
	if kr, exists = s.keyRotators[channelID]; exists {
		kr.SetKeys(keys)
		return kr
	}
	kr = providers.NewKeyRotator(keys)
	s.keyRotators[channelID] = kr
	return kr
}

func (s *Service) providerConfigForChannel(channel config.Channel) (*providers.ProviderConfig, error) {
	apiKey := channel.APIKey
	if channel.ChannelType == "custom" && apiKey == "" {
		key, err := channelKeyProvider(channel.ChannelID)
		switch {
		case err == nil:
			apiKey = key
		case channelNeedsCredential(channel):
			// For channels that declare credentials (apikey/oauth/web-cookie), a read failure must surface an explicit config error.
			return nil, err
		default:
			// Free noauth channels have no key to begin with: the Windows/Linux keychain returns an error when the entry is missing,
			// so it must be tolerated here, otherwise "no auth needed" free channels would fail directly inside the gateway.
			logging.Warningf("gateway: no stored key for noauth channel %s: %v", channel.ChannelID, err)
		}
	}

	// P2-6: subscription accounts prefer the OAuth token and fall back to the API Key if refresh fails; when neither is available, return an explicit error
	// rather than silently sending an unauthenticated request (otherwise upstream just returns a hard-to-diagnose 401).
	if channel.OAuthRefreshToken != "" && channel.OAuthTokenURL != "" {
		// Prefer the latest rotated refresh token in memory to avoid reusing a stale, invalidated token (CL-11).
		refreshToken := channel.OAuthRefreshToken
		if cached := s.oauthRefresher.GetToken(channel.ChannelID); cached != nil && cached.RefreshToken != "" {
			refreshToken = cached.RefreshToken
		}
		credential, mode, err := s.oauthRefresher.ResolveCredentials(providers.SubscriptionCredentials{
			ChannelID:      channel.ChannelID,
			RefreshToken:   refreshToken,
			ClientID:       channel.OAuthClientID,
			ClientSecret:   channel.OAuthClientSecret,
			TokenURL:       channel.OAuthTokenURL,
			APIKeyFallback: apiKey,
		})
		if err != nil {
			return nil, err
		}
		if mode == providers.CredentialModeAPIKey {
			logging.Warningf("gateway: 订阅账户令牌刷新失败，已降级到 API Key（channel %s）", channel.ChannelID)
		}
		apiKey = credential
	}

	return &providers.ProviderConfig{
		ChannelType:            channel.ChannelType,
		ProviderType:           channel.ProviderType,
		BaseURL:                channel.BaseURL,
		APIKey:                 apiKey,
		PlatformToken:          s.authSvc.GetPlatformToken(),
		ProviderSpecificConfig: channel.ProviderSpecificConfig,
	}, nil
}

// channelNeedsCredential reports whether the channel declares a required credential type (apikey/oauth/web-cookie).
// Channels that declare none or are noauth are allowed to egress without a key (the free channel case).
func channelNeedsCredential(channel config.Channel) bool {
	if channel.OAuthRefreshToken != "" && channel.OAuthTokenURL != "" {
		return true
	}
	authType := ""
	if channel.ProviderSpecificConfig != nil {
		authType = strings.ToLower(strings.TrimSpace(channel.ProviderSpecificConfig["auth_type"]))
	}
	switch authType {
	case "apikey", "api_key", "oauth", "web-cookie", "session":
		return true
	}
	return false
}

func statusFromProviderError(err *providers.ProviderError) int {
	if err == nil {
		return http.StatusBadGateway
	}
	if err.StatusCode > 0 {
		return err.StatusCode
	}
	switch err.Type {
	case "configuration_error":
		return http.StatusBadRequest
	case "network_error":
		return http.StatusBadGateway
	default:
		return http.StatusBadGateway
	}
}

func (s *Service) penaltyKey(step routing.PlanStep) string {
	return step.Channel.ChannelID + ":" + step.UpstreamModel
}

func (s *Service) sortCandidatesByPenalty(candidates []routing.PlanStep) []routing.PlanStep {
	if len(candidates) <= 1 {
		return candidates
	}

	type weighted struct {
		step    routing.PlanStep
		penalty int
	}

	weightedSteps := make([]weighted, len(candidates))
	for i, step := range candidates {
		p := s.penaltyMgr.GetPenalty(s.penaltyKey(step))
		weightedSteps[i] = weighted{step: step, penalty: p}
	}

	for i := 0; i < len(weightedSteps); i++ {
		for j := i + 1; j < len(weightedSteps); j++ {
			if weightedSteps[j].penalty < weightedSteps[i].penalty {
				weightedSteps[i], weightedSteps[j] = weightedSteps[j], weightedSteps[i]
			}
		}
	}

	result := make([]routing.PlanStep, len(weightedSteps))
	for i, ws := range weightedSteps {
		result[i] = ws.step
	}
	return result
}

func (s *Service) recordPenaltySuccess(step routing.PlanStep) {
	s.penaltyMgr.RecordSuccess(s.penaltyKey(step))
}

func (s *Service) recordPenaltyRateLimit(step routing.PlanStep) {
	s.penaltyMgr.RecordRateLimit(s.penaltyKey(step))
}

// circuitBreakerCounts decides whether an upstream failure should count toward the circuit breaker. Only server errors (5xx) and network
// errors count; client errors (401/403/404/429 and other 4xx) do not, avoiding a single bad key or a single rate limit from
// tripping the whole channel's circuit breaker.
func circuitBreakerCounts(err error) bool {
	if err == nil {
		return false
	}
	var pe *providers.ProviderError
	if errors.As(err, &pe) {
		return pe.StatusCode == 0 || pe.StatusCode >= 500
	}
	return true
}

func summarizeRoutePlan(plan []routing.PlanStep) string {
	if len(plan) == 0 {
		return ""
	}
	items := make([]string, 0, len(plan))
	for _, step := range plan {
		items = append(items, fmt.Sprintf("%s:%s", step.Channel.ChannelID, step.UpstreamModel))
	}
	return strings.Join(items, " -> ")
}

func summarizeAttemptTrace(attempts []logs.RouteStep) string {
	if len(attempts) == 0 {
		return ""
	}
	items := make([]string, 0, len(attempts))
	for _, step := range attempts {
		item := fmt.Sprintf("%s:%s(%s", step.ChannelID, step.UpstreamModel, step.Status)
		if step.StepRole != "" {
			item += fmt.Sprintf(",%s", step.StepRole)
		}
		if step.Error != "" {
			item += "," + step.Error
		}
		item += ")"
		items = append(items, item)
	}
	return strings.Join(items, " -> ")
}

// grantRelayError preserves the HTTP status and structured error code returned by the relay (grant_exhausted / grant_expired ...),
// so upper layers can distinguish "quota exhausted" from ordinary network errors and the front end can offer renewal guidance (R1-1).
type grantRelayError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *grantRelayError) Error() string { return e.Message }

// parseGrantRelayError parses a relay error body: {"error":"...","code":"grant_exhausted"}.
// On parse failure it keeps the raw text and sets code to grant_relay_error.
func parseGrantRelayError(status int, body []byte) *grantRelayError {
	ge := &grantRelayError{StatusCode: status, Code: "grant_relay_error", Message: fmt.Sprintf("grant relay returned %d: %s", status, string(body))}
	var payload struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if json.Unmarshal(body, &payload) == nil {
		if payload.Code != "" {
			ge.Code = payload.Code
		}
		if payload.Error != "" {
			ge.Message = payload.Error
		}
	}
	return ge
}

// forwardViaGrant routes a request through the enterprise relay gateway using the
// user's active Token Market grant.
//
// Protocol and model handling:
//   - Select the relay endpoint by request source protocol (/relay/messages, /relay/responses, /relay/gemini/*,
//     /relay/chat/completions), passed through by the relay to A's upstream; the response keeps the same protocol, so the client needs no conversion.
//   - When upstreamModel is non-empty it rewrites the request body model and attaches X-Upstream-Model for the relay to account and override.
func (s *Service) forwardViaGrant(ctx context.Context, relayURL, grantID string, sourceFormat protocol.Format,
	upstreamModel, requestedPath string, bodyBytes []byte) (*http.Response, error) {
	client := s.grantClient()

	body := bodyBytes
	if upstreamModel != "" {
		var payload map[string]any
		if err := json.Unmarshal(bodyBytes, &payload); err == nil {
			payload["model"] = upstreamModel
			if out, err := json.Marshal(payload); err == nil {
				body = out
			}
		}
	}

	url := strings.TrimRight(relayURL, "/") + grantRelayPath(sourceFormat, requestedPath)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.authSvc.GetPlatformToken())
	req.Header.Set("X-Grant-Id", grantID)
	if upstreamModel != "" {
		req.Header.Set("X-Upstream-Model", upstreamModel)
	}
	// Pass through the protocol version headers the SDK depends on.
	for _, h := range []string{"anthropic-version", "anthropic-beta", "openai-beta", "x-goog-user-project"} {
		if v := reqHeaderValue(ctx, h); v != "" {
			req.Header.Set(h, v)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return nil, parseGrantRelayError(resp.StatusCode, bodyBytes)
	}
	return resp, nil
}

// grantRelayPath selects the relay endpoint by source protocol.
func grantRelayPath(sourceFormat protocol.Format, requestedPath string) string {
	switch sourceFormat {
	case protocol.FormatAnthropic:
		return "/relay/messages"
	case protocol.FormatOpenAIResponses:
		return "/relay/responses"
	case protocol.FormatGemini:
		if requestedPath != "" {
			return "/relay/gemini" + requestedPath
		}
		return "/relay/gemini"
	default:
		return "/relay/chat/completions"
	}
}

// reqHeaderValue gets the caller's request header from the context (injected by handleChat).
func reqHeaderValue(ctx context.Context, key string) string {
	if h, ok := ctx.Value(grantHeaderCtxKey{}).(http.Header); ok {
		return h.Get(key)
	}
	return ""
}

type grantHeaderCtxKey struct{}

// proxyResponse copies an upstream HTTP response to the client ResponseWriter.
func (s *Service) proxyResponse(w http.ResponseWriter, resp *http.Response) {
	copyHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
