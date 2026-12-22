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
	"github.com/SeasAGI/SeasAGI-Client/internal/gateway/livetrace"
	"github.com/SeasAGI/SeasAGI-Client/internal/keychain"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
	"github.com/SeasAGI/SeasAGI-Client/internal/plugin"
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
			s.grantHTTPClient = &http.Client{Timeout: 300 * time.Second, Transport: providers.SharedTransport(), CheckRedirect: providers.SecureRedirectPolicyFunc}
		}
	})
	return s.grantHTTPClient
}

// forwardRequest tries each candidate step in order.
// When consecutive candidates share the same StepRole, they are treated as step-internal fallbacks.
// Request constraints (max_price, max_latency_ms, data_policy) are checked before sending.
//
// Nothing is written to the client here: every failure (including a streaming upstream that fails
// before its first valid output, see peekStreamStart) can still fail over. With Agent resilience
// mode enabled, channel-level 4xx errors also fail over (multi-channel only), and when every
// candidate is temporarily unavailable the request is held — cancellable through ctx — until a
// channel recovers or the configured maximum wait elapses.
func (s *Service) forwardRequest(ctx context.Context, candidates []routing.PlanStep, req *protocol.CanonicalRequest, sessionKey string) (*http.Response, *routing.PlanStep, []logs.RouteStep, error) {
	optCfg := s.configSvc.GetOptimizationConfig()
	sorted := s.orderCandidates(candidates, sessionKey, optCfg)
	policy := failoverPolicy{
		resilience:   s.configSvc.GetAgentResilience(),
		multiChannel: distinctChannelCount(sorted) > 1,
		classifier:   providers.NewErrorClassifier(),
	}
	attempts := make([]logs.RouteStep, 0, len(sorted))
	if len(sorted) == 0 {
		return nil, nil, attempts, &providers.ProviderError{Type: "no_available_channel", Message: "no upstream channel available for this request", StatusCode: http.StatusServiceUnavailable}
	}

	// lt is the live trace of this request (nil when untracked, e.g. background jobs).
	lt := livetrace.FromContext(ctx)
	var lastErr error
	var holdDeadline time.Time
	backoff := time.Duration(policy.resilience.RetryIntervalMs) * time.Millisecond
	maxBackoff := time.Duration(policy.resilience.MaxRetryIntervalMs) * time.Millisecond
	for {
		pass := s.forwardPass(ctx, sorted, req, sessionKey, optCfg, policy, &attempts)
		if pass.resp != nil {
			return pass.resp, pass.step, attempts, nil
		}
		if pass.fatal != nil {
			return nil, pass.step, attempts, pass.fatal
		}
		if pass.lastErr != nil {
			lastErr = pass.lastErr
		}
		if !policy.resilience.HoldEnabled() || !pass.transient {
			break
		}
		if holdDeadline.IsZero() {
			holdDeadline = time.Now().Add(time.Duration(policy.resilience.MaxWaitSec) * time.Second)
		}
		wait := holdWait(backoff, pass.nextReady, holdDeadline)
		if wait <= 0 {
			break
		}
		holdStart := time.Now()
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			holdStep := logs.RouteStep{
				ChannelID: holdRouteChannel,
				Status:    "hold_canceled",
				Error:     "client canceled while waiting for an upstream channel to recover",
				LatencyMs: time.Since(holdStart).Milliseconds(),
			}
			attempts = append(attempts, holdStep)
			lt.AddStep(livetrace.StepInfo{ChannelID: holdRouteChannel}, holdStep.Status, holdStep.Error, holdStep.LatencyMs)
			return nil, nil, attempts, clientCanceledError(ctx.Err())
		case <-timer.C:
		}
		holdStep := logs.RouteStep{
			ChannelID: holdRouteChannel,
			Status:    "hold_wait",
			Error:     "all candidates temporarily unavailable",
			LatencyMs: time.Since(holdStart).Milliseconds(),
		}
		attempts = append(attempts, holdStep)
		lt.AddStep(livetrace.StepInfo{ChannelID: holdRouteChannel}, holdStep.Status, holdStep.Error, holdStep.LatencyMs)
		if backoff *= 2; backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
	return nil, nil, attempts, lastErr
}

// holdRouteChannel labels hold-wait entries in the attempt trace.
const holdRouteChannel = "(hold)"

// minHoldWait keeps a hold loop from spinning when a recovery time has just been reached (for
// example while another request holds the single half-open probe slot).
const minHoldWait = 20 * time.Millisecond

// holdWait picks the next hold interval: the current backoff, shortened to the earliest known
// recovery time (circuit breaker reopening / key cooldown expiry), and capped by the deadline.
// It returns 0 once the deadline has been reached.
func holdWait(backoff time.Duration, nextReady, deadline time.Time) time.Duration {
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return 0
	}
	wait := backoff
	if !nextReady.IsZero() {
		if untilReady := time.Until(nextReady); untilReady < wait {
			wait = untilReady
		}
	}
	if wait < minHoldWait {
		wait = minHoldWait
	}
	if wait > remaining {
		wait = remaining
	}
	return wait
}

// orderCandidates applies session stickiness, health filtering, enterprise-first ordering and
// penalty sorting to the routing plan.
func (s *Service) orderCandidates(candidates []routing.PlanStep, sessionKey string, optCfg config.OptimizationConfig) []routing.PlanStep {
	if optCfg.StickyEnabled && s.pluginActive(plugin.NameSessionSticky) {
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
	sorted := append(enterpriseFirst, platformFallback...)

	if optCfg.PenaltyEnabled {
		sorted = s.sortCandidatesByPenalty(sorted)
	}
	return sorted
}

func distinctChannelCount(steps []routing.PlanStep) int {
	seen := make(map[string]struct{}, len(steps))
	for _, step := range steps {
		seen[step.Channel.ChannelID] = struct{}{}
	}
	return len(seen)
}

// passResult is the outcome of one pass over all candidates.
type passResult struct {
	resp *http.Response
	step *routing.PlanStep
	// fatal stops failover and is surfaced to the client (non-retryable error or client cancel).
	fatal   error
	lastErr error
	// transient is set when at least one candidate is only temporarily unavailable (circuit open,
	// keys cooling down, concurrency limit, network/408/429/5xx failure), i.e. worth holding for.
	transient bool
	// nextReady is the earliest known time a candidate becomes available again (zero = unknown).
	nextReady time.Time
}

func (p *passResult) noteReady(at time.Time, ok bool) {
	if !ok || at.IsZero() {
		return
	}
	if p.nextReady.IsZero() || at.Before(p.nextReady) {
		p.nextReady = at
	}
}

// failoverPolicy decides whether a failed attempt may move on to the next candidate.
type failoverPolicy struct {
	resilience   config.AgentResilienceConfig
	multiChannel bool
	classifier   *providers.ErrorClassifier
}

// attemptOutcome is the policy verdict for one failed attempt.
type attemptOutcome struct {
	// retry: try the next candidate instead of failing the request.
	retry bool
	// transient: the failure may heal by itself, so holding for recovery is worthwhile.
	transient bool
}

func (p failoverPolicy) judge(err error) attemptOutcome {
	class, retryable := p.classifier.ClassifyError(err)
	if class == providers.ErrorClassCanceled {
		return attemptOutcome{}
	}
	var pe *providers.ProviderError
	isProviderErr := errors.As(err, &pe)
	if retryable {
		transient := true
		if isProviderErr {
			transient = isTransientStatus(pe.StatusCode)
		}
		return attemptOutcome{retry: true, transient: transient}
	}
	if !p.resilience.Enabled {
		return attemptOutcome{}
	}
	if !isProviderErr {
		// An executor-side failure without an HTTP status is a channel problem, not the request's.
		return attemptOutcome{retry: true}
	}
	if pe.StatusCode == 0 {
		// No HTTP status: executor/translation/configuration failure of this channel.
		return attemptOutcome{retry: true}
	}
	// Channel-level 4xx (credentials, permissions, model availability, billing) fail over only when
	// another channel exists; request-level errors (body format, context length) never do.
	if p.multiChannel && p.resilience.ChannelFailoverEnabled() && providers.IsChannelLevelClientError(pe.StatusCode, pe.Message) {
		return attemptOutcome{retry: true}
	}
	return attemptOutcome{}
}

// isTransientStatus reports whether an upstream status may heal by itself (network, timeout, rate
// limit, server error).
func isTransientStatus(status int) bool {
	return status == 0 || status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500
}

// clientCanceledError is returned when the caller went away before a response was committed.
func clientCanceledError(cause error) error {
	message := "request canceled by client"
	if cause != nil && !errors.Is(cause, context.Canceled) {
		message = "request aborted: " + cause.Error()
	}
	return &providers.ProviderError{Type: "client_canceled", Message: message, StatusCode: 499}
}

// forwardPass tries every candidate once, in order.
func (s *Service) forwardPass(ctx context.Context, sorted []routing.PlanStep, req *protocol.CanonicalRequest, sessionKey string,
	optCfg config.OptimizationConfig, policy failoverPolicy, attempts *[]logs.RouteStep) passResult {
	var res passResult
	lt := livetrace.FromContext(ctx)

	// Track step roles for within-step fallback detection
	var prevStepRole string
	for i := range sorted {
		step := sorted[i]
		attempt := logs.RouteStep{
			ChannelID:     step.Channel.ChannelID,
			UpstreamModel: step.UpstreamModel,
			StepRole:      step.StepRole,
			WithinStep:    step.StepRole != "" && step.StepRole == prevStepRole,
		}
		prevStepRole = step.StepRole
		traceInfo := traceStepInfo(step, attempt.WithinStep)
		// round > 0 once this candidate reached the upstream stage (see StartRound below); the live
		// trace then updates that round, otherwise the skipped hop is appended as-is.
		round := 0

		// Time each attempt uniformly: whether success, breaker open, config error, or concurrency limit, record this attempt's duration.
		stepStart := time.Now()
		recordAttempt := func() {
			attempt.LatencyMs = time.Since(stepStart).Milliseconds()
			*attempts = append(*attempts, attempt)
			if round > 0 {
				lt.FinishRound(round, attempt.Status, attempt.Error, attempt.LatencyMs)
			} else {
				lt.AddStep(traceInfo, attempt.Status, attempt.Error, attempt.LatencyMs)
			}
		}

		if err := ctx.Err(); err != nil {
			res.fatal = clientCanceledError(err)
			return res
		}

		// R2-D5 pre-flight: a free channel the latest catalog snapshot
		// marks unusable (quota exhausted, locked, ended) is skipped
		// before dispatch instead of burning an upstream attempt.
		if provider := s.freeChannelProviderFor(step.Channel.ChannelID); provider != "" && s.freeChannelBlocked(provider) {
			attempt.Status = "free_quota_exhausted"
			attempt.Error = "free channel quota exhausted or unavailable"
			recordAttempt()
			res.lastErr = fmt.Errorf("free channel %s quota exhausted", provider)
			continue
		}

		cb := s.getCircuitBreaker(step.Channel.ChannelID)
		allowed, probe := cb.TryAcquire()
		if !allowed {
			attempt.Status = "circuit_open"
			attempt.Error = "circuit breaker is open"
			recordAttempt()
			res.lastErr = fmt.Errorf("circuit breaker open for channel %s", step.Channel.ChannelID)
			res.transient = true
			res.noteReady(cb.NextAttemptAt())
			continue
		}
		// A half-open probe must always be settled: success/failure verdicts settle it below; every
		// other exit (config error, local limits, client cancel, non-counting errors) releases it.
		probeSettled := false
		releaseProbe := func() {
			if probe && !probeSettled {
				probeSettled = true
				cb.ReleaseProbe()
			}
		}

		providerCfg, err := s.providerConfigForChannel(step.Channel)
		if err != nil {
			releaseProbe()
			attempt.Status = "configuration_error"
			attempt.Error = err.Error()
			recordAttempt()
			res.lastErr = err
			continue
		}

		// Multi-key rotation: try multiple keys in sequence within one candidate channel. Keys on cooldown (equivalent to "blocked")
		// are skipped, and keys that fail auth / hit rate limits are put on cooldown -- avoiding always using keys[0] and avoiding
		// skipping the whole channel because of a single bad key.
		keyCandidates := step.Channel.APIKeys
		rotateKeys := len(keyCandidates) > 1

		// Per-channel concurrency limit (P2-23)
		if !s.concurrencyLimiter.Acquire(step.Channel.ChannelID) {
			releaseProbe()
			attempt.Status = "concurrency_limit"
			attempt.Error = "channel at max concurrent requests"
			recordAttempt()
			res.lastErr = fmt.Errorf("channel %s at concurrency limit", step.Channel.ChannelID)
			res.transient = true
			continue
		}
		// For streaming requests the slot must be held until the response body is fully read/closed, otherwise MaxConcurrent is meaningless for streaming (CL-15).
		var releaseOnce sync.Once
		channelID := step.Channel.ChannelID
		releaseSlot := func() {
			releaseOnce.Do(func() { s.concurrencyLimiter.Release(channelID) })
		}

		// The reasoning placeholder is determined per candidate channel: it does not modify the original request, so fallback to other providers is unaffected (CL-14).
		messages := req.Messages
		if protocol.NeedsReasoningContent(step.Channel.ProviderType, step.UpstreamModel) {
			messages = messagesWithReasoningPlaceholder(req.Messages)
		}

		executor := providers.ResolveExecutor(providerCfg)
		// Each upstream attempt is a live-trace round with its own context: the log page can abort
		// just this round (InterruptActiveRound) to fail over to the next candidate immediately.
		var roundCtx context.Context
		roundCtx, round = lt.StartRound(ctx, traceInfo)
		var upstreamResp *providers.UpstreamResponse
		var execErr error
		cooldownSkipped := 0
		var keyReady time.Time

		if rotateKeys {
			rotator := s.getKeyRotator(step.Channel.ChannelID, keyCandidates)
			tried := make(map[string]bool, len(keyCandidates))
			for k := 0; k < len(keyCandidates); k++ {
				if roundCtx.Err() != nil {
					break
				}
				key := rotator.Next()
				if key == "" || tried[key] {
					break
				}
				tried[key] = true
				if optCfg.CooldownEnabled && s.cooldownMgr.IsOnCooldown(key) {
					cooldownSkipped++
					if remaining := s.cooldownMgr.GetRemaining(key); remaining > 0 {
						if at := time.Now().Add(remaining); keyReady.IsZero() || at.Before(keyReady) {
							keyReady = at
						}
					}
					continue
				}
				cfg := *providerCfg
				cfg.APIKey = key
				attemptStart := time.Now()
				resp, err := executor.ChatCompletions(roundCtx, &cfg, &providers.UpstreamRequest{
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
			if upstreamResp == nil && execErr == nil && cooldownSkipped > 0 && ctx.Err() == nil {
				// Every key of this channel is cooling down: skip it without blaming the channel.
				releaseSlot()
				releaseProbe()
				attempt.Status = "key_cooldown"
				attempt.Error = fmt.Sprintf("all %d key(s) on cooldown", cooldownSkipped)
				recordAttempt()
				res.lastErr = &providers.ProviderError{Type: "key_cooldown", Message: "all keys of channel " + step.Channel.ChannelID + " are cooling down", StatusCode: http.StatusTooManyRequests, Retryable: true}
				res.transient = true
				res.noteReady(keyReady, !keyReady.IsZero())
				continue
			}
		} else {
			attemptStart := time.Now()
			upstreamResp, execErr = executor.ChatCompletions(roundCtx, providerCfg, &providers.UpstreamRequest{
				Model:    step.UpstreamModel,
				Messages: messages,
				Stream:   req.Stream,
				Extra:    req.Extra,
			})
			if execErr == nil {
				routing.RecordLatency(step.Channel.ChannelID, float64(time.Since(attemptStart).Milliseconds()))
			}
		}
		if execErr == nil && upstreamResp == nil {
			execErr = &providers.ProviderError{Type: "upstream_error", Message: "upstream returned no response", StatusCode: http.StatusBadGateway, Retryable: true}
		}
		if execErr == nil {
			// ENH-10: a streaming upstream that returns 200 and then closes, errors, or sends an error
			// event before its first valid output is a retryable failure; startup placeholder events
			// are held back and replayed once real output arrives.
			if req.Stream && upstreamResp.Body != nil {
				probed, probeErr := peekStreamStart(upstreamResp.Body)
				if probeErr != nil {
					execErr = preContentStreamError(probeErr)
				} else {
					upstreamResp.Body = probed
				}
			}
		}
		if execErr == nil {
			cb.RecordSuccess()
			probeSettled = true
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
			res.resp = &http.Response{
				StatusCode: upstreamResp.Status,
				Header:     upstreamResp.Headers,
				Body:       body,
			}
			res.step = &step
			return res
		}
		// Failure/fallback: return the slot immediately to avoid leaking concurrency quota on the error path.
		releaseSlot()

		// The client went away: stop without blaming the channel.
		if err := ctx.Err(); err != nil {
			releaseProbe()
			attempt.Status = "canceled"
			attempt.Error = "client canceled"
			recordAttempt()
			res.fatal = clientCanceledError(err)
			res.step = &step
			return res
		}

		// The user aborted this round from the log page: move on to the next candidate without
		// blaming the channel (no breaker failure, no penalty, no hold).
		if lt.Interrupted(round) {
			releaseProbe()
			attempt.Status = interruptedStatus
			attempt.Error = "upstream attempt interrupted by user"
			recordAttempt()
			res.lastErr = &providers.ProviderError{Type: "interrupted", Message: "upstream attempt interrupted by user; no further candidate succeeded", StatusCode: http.StatusBadGateway}
			continue
		}

		// The circuit breaker counts only server/network errors, avoiding a 4xx triggered by a single bad key from tripping the whole channel.
		if circuitBreakerCounts(execErr) {
			if probe {
				cb.RecordProbeFailure()
			} else {
				cb.RecordFailure()
			}
			probeSettled = true
		}
		releaseProbe()

		errMsg := execErr.Error()
		if cooldownSkipped > 0 {
			errMsg = fmt.Sprintf("%s (%d key(s) skipped on cooldown)", errMsg, cooldownSkipped)
		}
		// The upstream error body may echo the key, so sanitize it uniformly before persisting/returning to the frontend (CL-S13).
		attempt.Error = s.sanitizeClientError(errMsg)
		res.lastErr = execErr

		// Plugin surface: an upstream 429 fires onRateLimit, and the
		// failover-429 plugin's switch decides whether it may fail over
		// to the next candidate at all.
		var pe429 *providers.ProviderError
		is429 := errors.As(execErr, &pe429) && pe429.StatusCode == http.StatusTooManyRequests
		if is429 {
			s.emitPlugin(plugin.HookOnRateLimit, &plugin.PluginContext{
				RequestID: "",
				Model:     req.Model,
				Provider:  step.Channel.ProviderType,
				Metadata:  map[string]interface{}{"channel_id": step.Channel.ChannelID},
			})
		}
		outcome := policy.judge(execErr)
		if outcome.retry && is429 && !s.pluginActive(plugin.NameFailover429) {
			attempt.Status = "failure"
			recordAttempt()
			res.fatal = execErr
			res.step = &step
			return res
		}
		if outcome.retry {
			attempt.Status = "retryable_failure"
			var pe *providers.ProviderError
			if errors.As(execErr, &pe) && pe.StatusCode == http.StatusTooManyRequests && optCfg.PenaltyEnabled {
				s.recordPenaltyRateLimit(step)
			}
			recordAttempt()
			if outcome.transient {
				res.transient = true
				res.noteReady(cb.NextAttemptAt())
			}
			continue
		}
		attempt.Status = "failure"
		recordAttempt()
		res.fatal = execErr
		res.step = &step
		return res
	}
	return res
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
	credentialMode := ""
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
		credentialMode = mode
		if mode == providers.CredentialModeAPIKey {
			logging.Warningf("gateway: 订阅账户令牌刷新失败，已降级到 API Key（channel %s）", channel.ChannelID)
		}
		apiKey = credential
	}

	providerSpecificConfig := channel.ProviderSpecificConfig
	if credentialMode == providers.CredentialModeOAuth {
		// Thread the Codex account id captured at login/refresh to
		// the executor (ChatGPT-Account-Id header). Copy the map so
		// the channel's own config is never mutated; a value stored
		// on the channel at login wins over the cached one.
		if cached := s.oauthRefresher.GetToken(channel.ChannelID); cached != nil && cached.ChatGPTAccountID != "" &&
			providerSpecificConfig[providers.CodexAccountIDConfigKey] == "" {
			providerSpecificConfig = make(map[string]string, len(channel.ProviderSpecificConfig)+1)
			for k, v := range channel.ProviderSpecificConfig {
				providerSpecificConfig[k] = v
			}
			providerSpecificConfig[providers.CodexAccountIDConfigKey] = cached.ChatGPTAccountID
		}
	}

	return &providers.ProviderConfig{
		ChannelType:            channel.ChannelType,
		ProviderType:           channel.ProviderType,
		BaseURL:                channel.BaseURL,
		APIKey:                 apiKey,
		CredentialMode:         credentialMode,
		PlatformToken:          s.authSvc.GetPlatformToken(),
		ProviderSpecificConfig: providerSpecificConfig,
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
	case "client_canceled":
		return 499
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

// circuitBreakerCounts decides whether an upstream failure should count toward the circuit breaker. Only server errors (5xx), 408 and network
// errors count; client errors (401/403/404/429 and other 4xx) do not, avoiding a single bad key or a single rate limit from
// tripping the whole channel's circuit breaker.
func circuitBreakerCounts(err error) bool {
	if err == nil {
		return false
	}
	var pe *providers.ProviderError
	if errors.As(err, &pe) {
		if pe.Type == "canceled" || pe.Type == "client_canceled" || pe.Type == "configuration_error" {
			return false
		}
		return pe.StatusCode == 0 || pe.StatusCode == http.StatusRequestTimeout || pe.StatusCode >= 500
	}
	return !errors.Is(err, context.Canceled)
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
	// RelayRequestID is the relay's billing request id for this call
	// (X-SeasAGI-Request-Id response header), kept so the local log
	// can be matched against the platform ledger even when the call
	// failed (P0 reconciliation).
	RelayRequestID string
}

func (e *grantRelayError) Error() string { return e.Message }

// relayRequestIDFromErr returns the relay billing request id carried
// by a grant relay error, or "" for any other error.
func relayRequestIDFromErr(err error) string {
	var gre *grantRelayError
	if errors.As(err, &gre) && gre != nil {
		return gre.RelayRequestID
	}
	return ""
}

// parseGrantRelayError parses a relay error body: {"error":"...","code":"grant_exhausted"}.
// On parse failure it keeps the raw text and sets code to grant_relay_error.
func parseGrantRelayError(status int, body []byte, relayRequestID string) *grantRelayError {
	ge := &grantRelayError{StatusCode: status, Code: "grant_relay_error", Message: fmt.Sprintf("grant relay returned %d: %s", status, string(body)), RelayRequestID: relayRequestID}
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

	// The model this call is accounted under: the upstream model when
	// the caller pinned one, else the model named in the request body.
	// Resolved up front so failed calls can be activity-reported too.
	model := upstreamModel
	if model == "" {
		var probe struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(bodyBytes, &probe)
		model = probe.Model
	}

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

	// TM-18: seal the request when the seller's node publishes an
	// E2E key. The relay then handles only the envelope; the seller
	// requires-E2E case fails closed when no key is available.
	// TM-21 (review): E2E v1 is carried by the chat completions
	// endpoint only — the relay rejects sealed envelopes elsewhere.
	// Non-chat grant calls keep their plaintext behavior unless the
	// seller requires E2E, which fails here with a clear error
	// instead of sending a call the relay would reject anyway.
	sealed := false
	var sealRespKey []byte
	var sealReqID string
	sealable := grantRelayPath(sourceFormat, requestedPath) == "/relay/chat/completions"
	if info := s.e2eInfoForGrant(grantID); info != nil {
		switch {
		case sealable && info.PubKey != "":
			envBytes, respKey, reqID, serr := sealE2ERequest(info.PubKey, grantID, body)
			if serr != nil {
				return nil, fmt.Errorf("sealing market request failed: %w", serr)
			}
			body = envBytes
			sealed, sealRespKey, sealReqID = true, respKey, reqID
		case info.Required && !sealable:
			return nil, fmt.Errorf("seller requires end-to-end encryption, which this endpoint cannot carry yet (chat completions only)")
		case info.Required:
			return nil, fmt.Errorf("seller requires end-to-end encryption but no node key is available for this grant")
		}
	}

	url := strings.TrimRight(relayURL, "/") + grantRelayPath(sourceFormat, requestedPath)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if sealed {
		req.Header.Set(e2eHeader, "1")
	}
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
		// TM-6/P0: a bought call that never got a response still counts
		// in the activity window, as an error.
		recordMarketActivityResult("buyer", grantID, model, 0, 0, true)
		return nil, err
	}
	if resp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if sealed {
			if plain, perr := io.ReadAll(newE2EDecryptReader(io.NopCloser(bytes.NewReader(errBody)), sealRespKey, grantID, sealReqID)); perr == nil && len(plain) > 0 {
				errBody = plain
			}
		}
		// TM-6/P0: relay error responses count as error outcomes in
		// the activity window (error bodies carry no usage object).
		recordMarketActivityResult("buyer", grantID, model, 0, 0, true)
		return nil, parseGrantRelayError(resp.StatusCode, errBody, resp.Header.Get(nodeHeaderRequestID))
	}
	// TM-6: count this consumption for the 30s activity report. The
	// tail reader extracts the usage object when the body completes.
	if sealed {
		// TM-18: the tail reader must see plaintext (it extracts
		// usage for the TM-6 buyer report), so decryption sits
		// directly on the wire body.
		resp.Body = newE2EDecryptReader(resp.Body, sealRespKey, grantID, sealReqID)
	}
	resp.Body = &usageTailReader{ReadCloser: resp.Body, grantID: grantID, model: model}
	return resp, nil
}

// grantE2EInfo mirrors the platform's per-grant E2E view
// (GET /token-market/grants/:id/e2e-key).
type grantE2EInfo struct {
	Available bool   `json:"available"`
	Required  bool   `json:"e2e_required"`
	PubKey    string `json:"e2e_pubkey"`
	NodeID    string `json:"node_id"`
}

type cachedE2EInfo struct {
	info *grantE2EInfo
	at   time.Time
}

// e2eInfoForGrant fetches (and briefly caches) the seller node's
// E2E parameters for a grant. A fetch error serves the last known
// value when one exists — a seller's require-E2E stance must not be
// forgotten just because the platform hiccuped.
func (s *Service) e2eInfoForGrant(grantID string) *grantE2EInfo {
	s.e2eInfoMu.Lock()
	defer s.e2eInfoMu.Unlock()
	if s.e2eInfoCache == nil {
		s.e2eInfoCache = make(map[string]*cachedE2EInfo)
	}
	if hit, ok := s.e2eInfoCache[grantID]; ok && time.Since(hit.at) < time.Minute {
		return hit.info
	}
	status, raw, err := s.authSvc.DoPlatformRequest(http.MethodGet, "/token-market/grants/"+grantID+"/e2e-key", nil)
	if err == nil && status < 400 {
		var payload struct {
			Data grantE2EInfo `json:"data"`
		}
		if json.Unmarshal(raw, &payload) == nil {
			info := payload.Data
			s.e2eInfoCache[grantID] = &cachedE2EInfo{info: &info, at: time.Now()}
			return &info
		}
	}
	if hit, ok := s.e2eInfoCache[grantID]; ok {
		return hit.info
	}
	return nil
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
