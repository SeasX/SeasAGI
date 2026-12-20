package gateway

import (
	"net/http"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/plugin"
)

// rateLimitGlobalKey is the global rate limit counter key; per-channel counter keys are prefixed with channelRateKey.
const rateLimitGlobalKey = "global"

// keyQuotaSubject: the local gateway has only one access token, so per-key quota is accounted under this fixed subject,
// with state persisted to ~/.seasagi/key_quotas.json so it survives restarts.
const keyQuotaSubject = "local-access-token"

func channelRateKey(channelID string) string { return "channel:" + channelID }

type tokenSample struct {
	at     time.Time
	tokens int64
}

// rateLimitWindow is the sliding window state for a single key (last 1 minute).
type rateLimitWindow struct {
	reqs   []time.Time
	tokens []tokenSample
	last   time.Time
}

// rateLimiter is the request-level rate limit executor: RPM / TPM / min interval / global concurrency.
// The monthly cost hard limit relies on the usage.Service aggregate and is not in this struct.
type rateLimiter struct {
	mu       sync.Mutex
	windows  map[string]*rateLimitWindow
	inflight int
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{windows: make(map[string]*rateLimitWindow)}
}

// acquireConcurrent takes one global concurrency slot; max<=0 means unlimited. Returns false when over the limit.
func (l *rateLimiter) acquireConcurrent(max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if max > 0 && l.inflight >= max {
		return false
	}
	l.inflight++
	return true
}

func (l *rateLimiter) releaseConcurrent() {
	l.mu.Lock()
	if l.inflight > 0 {
		l.inflight--
	}
	l.mu.Unlock()
}

// admit decides whether a key is allowed; when allowed it records this request (for RPM and min-interval counting).
// When MaxWaitMs > 0, after being limited it retries in 50ms steps until allowed or timed out.
func (l *rateLimiter) admit(key string, lim config.RateLimitConfig) (bool, string) {
	deadline := time.Now().Add(time.Duration(lim.MaxWaitMs) * time.Millisecond)
	for {
		ok, reason := l.tryAdmit(key, lim)
		if ok {
			return true, ""
		}
		if lim.MaxWaitMs <= 0 || !time.Now().Before(deadline) {
			return false, reason
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (l *rateLimiter) tryAdmit(key string, lim config.RateLimitConfig) (bool, string) {
	now := time.Now()
	cutoff := now.Add(-time.Minute)

	l.mu.Lock()
	defer l.mu.Unlock()

	w := l.windows[key]
	if w == nil {
		w = &rateLimitWindow{}
		l.windows[key] = w
	}
	w.reqs = pruneTimes(w.reqs, cutoff)
	w.tokens = pruneSamples(w.tokens, cutoff)

	if lim.MinIntervalMs > 0 && !w.last.IsZero() &&
		now.Sub(w.last) < time.Duration(lim.MinIntervalMs)*time.Millisecond {
		return false, "min_interval"
	}
	if lim.DefaultRPM > 0 && len(w.reqs) >= lim.DefaultRPM {
		return false, "rpm"
	}
	if lim.DefaultTPM > 0 {
		var used int64
		for _, s := range w.tokens {
			used += s.tokens
		}
		if used >= int64(lim.DefaultTPM) {
			return false, "tpm"
		}
	}

	w.reqs = append(w.reqs, now)
	w.last = now
	return true, ""
}

// addTokens backfills the token count already consumed by a key (called after response capture, for the next TPM decision).
func (l *rateLimiter) addTokens(key string, tokens int64) {
	if tokens <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.windows[key]
	if w == nil {
		w = &rateLimitWindow{}
		l.windows[key] = w
	}
	w.tokens = append(w.tokens, tokenSample{at: time.Now(), tokens: tokens})
}

func pruneTimes(ts []time.Time, cutoff time.Time) []time.Time {
	idx := 0
	for idx < len(ts) && ts[idx].Before(cutoff) {
		idx++
	}
	return ts[idx:]
}

func pruneSamples(ss []tokenSample, cutoff time.Time) []tokenSample {
	idx := 0
	for idx < len(ss) && ss[idx].at.Before(cutoff) {
		idx++
	}
	return ss[idx:]
}

// effectiveRateLimit overlays per-channel overrides onto the global config (a zero override value falls back to global).
func effectiveRateLimit(base config.RateLimitConfig, ov *config.ChannelRateLimit) config.RateLimitConfig {
	if ov == nil {
		return base
	}
	if ov.RPM > 0 {
		base.DefaultRPM = ov.RPM
	}
	if ov.TPM > 0 {
		base.DefaultTPM = ov.TPM
	}
	if ov.MinIntervalMs > 0 {
		base.MinIntervalMs = ov.MinIntervalMs
	}
	if ov.MaxConcurrent > 0 {
		base.MaxConcurrent = ov.MaxConcurrent
	}
	return base
}

func writeRateLimitError(w http.ResponseWriter, reason string) {
	w.Header().Set("Retry-After", "1")
	writeJSONError(w, http.StatusTooManyRequests, "Rate limit exceeded: "+reason)
}

// checkRateLimits is the global pre-check: monthly cost hard limit, RPM / TPM / min interval, global concurrency.
// The returned release must be called when the request ends; when ok=false an error response has already been written.
func (s *Service) checkRateLimits(w http.ResponseWriter) (func(), bool) {
	cfg := s.configSvc.GetRateLimitConfig()

	// Per-key monthly USD quota (persisted); reject new requests once the limit is reached; quota reset is handled monthly in the quota module.
	if limit, used, ok := s.keyQuota.GetQuota(keyQuotaSubject); ok && limit > 0 && used >= limit {
		writeJSONError(w, http.StatusPaymentRequired,
			"Per-key monthly quota exceeded; raise the quota or wait for the monthly reset")
		return nil, false
	}

	if cfg.MonthlyCostLimitUSD > 0 {
		if svc := s.currentUsageService(); svc != nil {
			if svc.GetUsageSummary().MonthCostUSD >= cfg.MonthlyCostLimitUSD {
				writeJSONError(w, http.StatusPaymentRequired,
					"Monthly cost limit exceeded; requests are blocked until the limit is raised or the month resets")
				return nil, false
			}
		}
	}

	if !cfg.Enabled {
		return func() {}, true
	}

	if ok, reason := s.rateLimiter.admit(rateLimitGlobalKey, cfg); !ok {
		writeRateLimitError(w, reason)
		return nil, false
	}
	if !s.rateLimiter.acquireConcurrent(cfg.MaxConcurrent) {
		writeRateLimitError(w, "max_concurrent")
		return nil, false
	}
	return s.rateLimiter.releaseConcurrent, true
}

// checkChannelRateLimit overlays per-channel overrides when the target channel is known (skipped when there is no override).
func (s *Service) checkChannelRateLimit(w http.ResponseWriter, channelID string) bool {
	cfg := s.configSvc.GetRateLimitConfig()
	if !cfg.Enabled || channelID == "" {
		return true
	}
	// The rate-limit plugin's switch governs the gateway limiter.
	if !s.pluginActive(plugin.NameRateLimit) {
		return true
	}
	ov := cfg.ChannelOverrides[channelID]
	if ov == nil {
		return true
	}
	if ok, reason := s.rateLimiter.admit(channelRateKey(channelID), effectiveRateLimit(cfg, ov)); !ok {
		s.emitPlugin(plugin.HookOnRateLimit, &plugin.PluginContext{
			Metadata: map[string]interface{}{"channel_id": channelID, "source": "local_limiter"},
		})
		writeRateLimitError(w, reason)
		return false
	}
	return true
}

// recordUsageAndTokens records usage and backfills token consumption into the limiter's global and channel windows.
func (s *Service) recordUsageAndTokens(c *usageCapture, meta usageMeta) {
	// R2-11: free-channel traffic records at zero local cost, using
	// the same free-channel resolution as the platform usage report.
	meta.FreeChannel = s.freeChannelProviderFor(meta.ChannelID) != ""
	tokens, costUSD := c.recordUsage(s.currentUsageService(), meta)
	// Free channels imported from the Token market are client-direct, so the enterprise server
	// only learns about their use from this report. Report once per successful request.
	if status, _, _, _ := c.usageSnapshot(); status < http.StatusBadRequest {
		s.notifyFreeChannelUsage(meta.ChannelID)
	}
	// ENH-5 post_call: run response-side content detection on non-streaming response bodies (log only, no rewrite).
	if s.security != nil {
		if _, _, _, body := c.usageSnapshot(); len(body) > 0 {
			s.security.governResponse(s.configSvc.GetSecurityConfig(), string(body))
		}
	}
	if tokens <= 0 {
		return
	}
	s.rateLimiter.addTokens(rateLimitGlobalKey, tokens)
	if meta.ChannelID != "" {
		s.rateLimiter.addTokens(channelRateKey(meta.ChannelID), tokens)
	}
	if costUSD > 0 && !s.keyQuota.Deduct(keyQuotaSubject, costUSD) {
		logging.Warningf("gateway: key quota exceeded after recording usage (cost %.6f USD)", costUSD)
	}
}
