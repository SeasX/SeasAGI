package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/SeasAGI/SeasAGI-Client/internal/cache"
	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

// cacheStoreOps tracks the write count, used to trigger expiry cleanup periodically.
var cacheStoreOps atomic.Int64

// ResponseCacheStats is a snapshot of cache hit/miss statistics (ENH-6).
type ResponseCacheStats struct {
	Enabled        bool    `json:"enabled"`
	HitCount       int64   `json:"hit_count"`
	MissCount      int64   `json:"miss_count"`
	HitRate        float64 `json:"hit_rate"`
	SavedTokens    int64   `json:"saved_tokens"`
	SavedCostMicro int64   `json:"saved_cost_micro"`
	Entries        int     `json:"entries"`
}

var cacheParamKeys = []string{
	"temperature", "top_p", "top_k", "max_tokens", "max_output_tokens", "max_completion_tokens",
	"seed", "stop", "presence_penalty", "frequency_penalty", "response_format", "tool_choice",
	"tools", "reasoning_effort", "modalities", "user",
}

// responseCacheManager returns the cache manager for the current config; it is rebuilt when config changes.
func (s *Service) responseCacheManager() *cache.Manager {
	cfg := s.configSvc.GetResponseCacheConfig()
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.responseCacheMgr == nil ||
		s.responseCacheCfg.Enabled != cfg.Enabled ||
		s.responseCacheCfg.TTLSeconds != cfg.TTLSeconds ||
		s.responseCacheCfg.MaxEntries != cfg.MaxEntries {
		s.responseCacheMgr = cache.NewManager(cache.NewMemoryStore(), cache.CacheConfig{
			Enabled:    cfg.Enabled,
			TTLSeconds: cfg.TTLSeconds,
			MaxEntries: cfg.MaxEntries,
		})
		s.responseCacheCfg = cfg
	}
	return s.responseCacheMgr
}

// cacheKeyFor decides whether a request is cacheable and generates an isolation key.
// Only non-streaming text chat is cached; sensitive, multimodal, and streaming requests are never cached.
// Tool-bearing requests are cached under a tools-schema fingerprint (MAG-8), so a schema change alters the key.
func (s *Service) cacheKeyFor(r *http.Request, req *protocol.CanonicalRequest, rawBody map[string]any, requestedModel string, sensitive bool) (string, bool) {
	if s == nil || req == nil || req.Stream || sensitive {
		return "", false
	}
	if !s.configSvc.GetResponseCacheConfig().Enabled {
		return "", false
	}
	switch r.URL.Path {
	case "/v1/chat/completions", "/v1/messages":
	default:
		return "", false
	}
	if len(req.Messages) == 0 {
		return "", false
	}
	for _, msg := range req.Messages {
		if _, multimodal := msg["content"].([]any); multimodal {
			return "", false
		}
	}
	if rawBody != nil {
		if _, hasAudio := rawBody["audio"]; hasAudio {
			return "", false
		}
		if mods, ok := rawBody["modalities"].([]any); ok && len(mods) > 0 {
			if len(mods) > 1 || mods[0] != "text" {
				return "", false
			}
		}
	}

	params := map[string]any{"stream": false}
	if rawBody != nil {
		for _, key := range cacheParamKeys {
			if v, ok := rawBody[key]; ok {
				params[key] = v
			}
		}
	}
	// Isolation dimensions: caller credentials + tenant/user headers, ensuring no reuse across keys / tenants.
	params["auth"] = hashHeader(r.Header.Get("Authorization"))
	params["tenant"] = r.Header.Get("X-Tenant-Id")
	params["user"] = firstNonEmptyHeader(r, "X-User-Id", "X-Device-Id")

	// The protocol/path must be part of the cache key: the same messages via /v1/chat/completions and /v1/messages yield different response formats,
	// and a shared key would return an Anthropic response to an OpenAI client (and vice versa).
	params["path"] = r.URL.Path
	if req.SourceFormat != "" {
		params["source_format"] = string(req.SourceFormat)
	}
	// Compression/injection config changes the final response content, so old cache entries must be invalidated after a switch, otherwise answers from the old config would be hit.
	cfg := s.configSvc.GetConfig()
	params["rtk"] = cfg.RTKEnabled
	params["rtk_max"] = cfg.RTKMaxOutputChars
	params["caveman"] = cfg.CavemanEnabled
	if cfg.CavemanEnabled {
		params["caveman_style"] = cfg.CavemanStyle
	}

	baseKey := cache.GenerateKey(strings.TrimSpace(requestedModel), req.Messages, params)
	return s.cacheKeyV2(baseKey, req, rawBody), true
}

// cacheKeyV2 composes the final cache key (MAG-8). The base key keeps the
// existing message/param normalization; the tools schema is fingerprinted
// canonically so a tool definition change invalidates cached responses.
func (s *Service) cacheKeyV2(baseKey string, req *protocol.CanonicalRequest, rawBody map[string]any) string {
	policyVersion := DefaultCachePolicyVersion
	if s != nil && s.configSvc != nil {
		// A security policy change (e.g. enabling masking) is not cache-safe; fold
		// the current policy into the version so old entries are not reused.
		sec := s.configSvc.GetSecurityConfig()
		if sec.PIIMaskingEnabled || sec.PromptInjectionAction == config.PromptInjectionBlock {
			policyVersion += ":strict"
		}
	}
	return BuildCacheKeyV2(baseKey, toolsForCacheKey(req, rawBody), "", policyVersion).Key()
}

// toolsForCacheKey extracts the tools definition from the canonical request or
// the raw body, preferring the canonical copy.
func toolsForCacheKey(req *protocol.CanonicalRequest, rawBody map[string]any) any {
	if req != nil && req.Extra != nil {
		if v, ok := req.Extra["tools"]; ok && v != nil {
			return v
		}
	}
	if rawBody != nil {
		if v, ok := rawBody["tools"]; ok {
			return v
		}
	}
	return nil
}

// cacheLookup reads the cache; on a hit, increments the hit statistics.
func (s *Service) cacheLookup(key, model string) ([]byte, bool) {
	mgr := s.responseCacheManager()
	if mgr == nil || !s.configSvc.GetResponseCacheConfig().Enabled {
		return nil, false
	}
	entry, ok := mgr.Get(key)
	if !ok || entry == nil || len(entry.Response) == 0 {
		s.cacheMu.Lock()
		s.cacheMisses++
		s.cacheMu.Unlock()
		return nil, false
	}
	s.recordCacheHit(model, entry.Response)
	return entry.Response, true
}

// cacheStore writes to the cache (successful responses only).
func (s *Service) cacheStore(key string, body []byte) {
	mgr := s.responseCacheManager()
	if mgr == nil || !s.configSvc.GetResponseCacheConfig().Enabled {
		return
	}
	mgr.Set(key, body)
	// Clean up expired entries once every 200 writes: previously Cleanup had no caller, so expired data could only be removed by LRU eviction.
	if cacheStoreOps.Add(1)%200 == 0 {
		mgr.Cleanup()
	}
}

func (s *Service) recordCacheHit(model string, body []byte) {
	var payload struct {
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			InputTokens      int64 `json:"input_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
			OutputTokens     int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(body, &payload)
	input := payload.Usage.PromptTokens
	if input == 0 {
		input = payload.Usage.InputTokens
	}
	output := payload.Usage.CompletionTokens
	if output == 0 {
		output = payload.Usage.OutputTokens
	}
	cost := usage.EstimateCostMicro(model, input, output)

	s.cacheMu.Lock()
	s.cacheHitAccount.RecordHit(input, output)
	s.cacheHits++
	s.cacheSavedTokens += input + output
	s.cacheSavedMicro += cost
	s.cacheMu.Unlock()
}

// ResponseCacheStats returns cache statistics for the hot-loaded usage page.
func (s *Service) ResponseCacheStats() ResponseCacheStats {
	cfg := s.configSvc.GetResponseCacheConfig()
	meta := ResponseCacheStats{Enabled: cfg.Enabled}
	s.cacheMu.Lock()
	meta.HitCount = s.cacheHits
	meta.MissCount = s.cacheMisses
	meta.SavedTokens = s.cacheSavedTokens
	meta.SavedCostMicro = s.cacheSavedMicro
	s.cacheMu.Unlock()
	total := meta.HitCount + meta.MissCount
	if total > 0 {
		meta.HitRate = float64(meta.HitCount) / float64(total) * 100
	}
	if mgr := s.responseCacheManager(); mgr != nil {
		meta.Entries = mgr.GetStats().TotalEntries
	}
	return meta
}

// ResetResponseCache clears the cache and statistics.
func (s *Service) ResetResponseCache() {
	if mgr := s.responseCacheManager(); mgr != nil {
		mgr.Flush()
	}
	s.cacheMu.Lock()
	s.cacheHits, s.cacheMisses, s.cacheSavedMicro, s.cacheSavedTokens = 0, 0, 0, 0
	s.cacheHitAccount = CacheHitAccount{}
	s.cacheMu.Unlock()
}

func hashHeader(v string) string {
	if v == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:8])
}

func firstNonEmptyHeader(r *http.Request, keys ...string) string {
	for _, key := range keys {
		if v := strings.TrimSpace(r.Header.Get(key)); v != "" {
			return v
		}
	}
	return ""
}
