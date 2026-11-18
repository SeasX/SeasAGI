package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/cache"
	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

// ResponseCacheStats 是缓存命中/未命中的统计快照（ENH-6）。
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

// responseCacheManager 按当前配置返回缓存管理器；配置变更时重建。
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

// cacheKeyFor 判断请求是否可缓存并生成隔离 key。
// 仅缓存非流式文本 chat；敏感请求、tools、多模态、流式一律不缓存。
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
		if tools, ok := rawBody["tools"].([]any); ok && len(tools) > 0 {
			return "", false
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
	// 隔离维度：调用方凭据 + 租户/用户头，保证跨 key / 跨租户不复用。
	params["auth"] = hashHeader(r.Header.Get("Authorization"))
	params["tenant"] = r.Header.Get("X-Tenant-Id")
	params["user"] = firstNonEmptyHeader(r, "X-User-Id", "X-Device-Id")

	return cache.GenerateKey(strings.TrimSpace(requestedModel), req.Messages, params), true
}

// cacheLookup 读取缓存；命中时累计命中统计。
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

// cacheStore 写入缓存（仅成功响应）。
func (s *Service) cacheStore(key string, body []byte) {
	mgr := s.responseCacheManager()
	if mgr == nil || !s.configSvc.GetResponseCacheConfig().Enabled {
		return
	}
	mgr.Set(key, body)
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
	s.cacheHits++
	s.cacheSavedTokens += input + output
	s.cacheSavedMicro += cost
	s.cacheMu.Unlock()
}

// ResponseCacheStats 返回缓存统计，供热加载的用量页展示。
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

// ResetResponseCache 清空缓存与统计。
func (s *Service) ResetResponseCache() {
	if mgr := s.responseCacheManager(); mgr != nil {
		mgr.Flush()
	}
	s.cacheMu.Lock()
	s.cacheHits, s.cacheMisses, s.cacheSavedMicro, s.cacheSavedTokens = 0, 0, 0, 0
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
