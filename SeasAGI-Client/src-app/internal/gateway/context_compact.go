package gateway

import (
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/ctxcompact"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
)

// promptCacheTTL is the longest prompt cache an upstream keeps warm; once a session sits idle longer
// the next request is a cache miss anyway, so compaction fires earlier than the hard size budget.
const promptCacheIdleTTL = 5 * time.Minute

// CompactStats is the credential-free counter surfaced in the execution analysis page.
type CompactStats struct {
	Passes       int `json:"passes"`
	Summarized   int `json:"summarized"`
	TokensSaved  int `json:"tokens_saved"`
	LastSavedPct int `json:"last_saved_percent"`
}

func compactOptionsFromConfig(cfg config.AppConfig) ctxcompact.Options {
	return ctxcompact.Options{
		Enabled:             cfg.ContextCompactEnabled,
		MaxTokens:           cfg.ContextCompactMaxTokens,
		UserBudget:          cfg.ContextCompactUserTokens,
		AssistantToolBudget: cfg.ContextCompactToolTokens,
		KeepImages:          true,
		KeepRecent:          2,
	}
}

// SetContextCompactConfig hot-reloads compaction settings after the user saves them.
func (s *Service) SetContextCompactConfig(enabled bool, maxTokens, userTokens, toolTokens int) {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	s.compactOpts.Enabled = enabled
	if maxTokens > 0 {
		s.compactOpts.MaxTokens = maxTokens
	}
	if userTokens > 0 {
		s.compactOpts.UserBudget = userTokens
	}
	if toolTokens > 0 {
		s.compactOpts.AssistantToolBudget = toolTokens
	}
}

func (s *Service) contextCompactOptions() ctxcompact.Options {
	s.compactMu.RLock()
	defer s.compactMu.RUnlock()
	return s.compactOpts
}

// markChatRequest records the request time and reports when the previous chat request happened.
func (s *Service) markChatRequest(now time.Time) time.Time {
	s.compactMu.Lock()
	defer s.compactMu.Unlock()
	prev := s.lastChatAt
	s.lastChatAt = now
	return prev
}

func (s *Service) recordCompaction(res ctxcompact.Result) {
	s.compactMu.Lock()
	s.compactStats.Passes++
	s.compactStats.Summarized += res.Summarized
	if res.OriginalTokens > res.CompactedTokens {
		s.compactStats.TokensSaved += res.OriginalTokens - res.CompactedTokens
	}
	s.compactStats.LastSavedPct = res.SavedPercent
	s.compactMu.Unlock()
	logging.Infof(
		"context_compact: trigger=%s messages=%d summarized=%d tokens=%d->%d saved=%d%%",
		res.Trigger, len(res.Messages), res.Summarized, res.OriginalTokens, res.CompactedTokens, res.SavedPercent,
	)
}

// GetContextCompactStats returns the accumulated compaction counters (never includes prompt content).
func (s *Service) GetContextCompactStats() CompactStats {
	s.compactMu.RLock()
	defer s.compactMu.RUnlock()
	return s.compactStats
}

// applyContextCompaction runs session compaction when enabled and records the outcome.
func (s *Service) applyContextCompaction(messages []map[string]any) []map[string]any {
	opts := s.contextCompactOptions()
	if !opts.Enabled {
		return messages
	}
	if prev := s.markChatRequest(time.Now()); !prev.IsZero() && time.Since(prev) > promptCacheIdleTTL {
		opts.CacheExpired = true
		// A cache miss costs a full re-read, so compact down to half the hard budget.
		opts.CacheMaxTokens = opts.MaxTokens / 2
	}
	res := ctxcompact.Compact(messages, opts)
	if res.Compacted {
		s.recordCompaction(res)
	}
	return res.Messages
}
