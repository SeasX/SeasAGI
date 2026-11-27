package gateway

import (
	"strconv"
	"strings"
	"time"
)

// promptCacheTTLProviders lists the providers known to accept a prompt-cache
// TTL hint on request cache_control blocks. Only these providers receive a TTL
// passthrough; unknown providers fall back to the upstream default so we never
// send a TTL hint an upstream does not understand (MAG-8).
var promptCacheTTLProviders = map[string]struct{}{
	"anthropic":         {},
	"claude":            {},
	"bedrock-anthropic": {},
	"vertex-anthropic":  {},
}

// promptCacheTTLFor reports whether a prompt-cache TTL may be passed through to
// the given provider. It returns the TTL to use and true only for known
// TTL-capable providers with a positive TTL; otherwise (0, false) tells callers
// to use the upstream default / omit the hint.
func promptCacheTTLFor(provider string, ttl time.Duration) (time.Duration, bool) {
	if ttl <= 0 {
		return 0, false
	}
	p := strings.ToLower(strings.TrimSpace(provider))
	if _, ok := promptCacheTTLProviders[p]; !ok {
		return 0, false
	}
	return ttl, true
}

// sanitizePromptCacheTTL strips unsupported prompt-cache TTL hints from a raw
// request body. It walks Anthropic-style cache_control blocks (messages content
// blocks and the top-level system field) and deletes the ttl when the provider
// is not known to support it. It reports whether the body was modified so the
// caller can re-serialize it (MAG-8).
func sanitizePromptCacheTTL(rawBody map[string]any, provider string) bool {
	if rawBody == nil {
		return false
	}
	modified := false
	if msgs, ok := rawBody["messages"].([]any); ok {
		for _, m := range msgs {
			msg, ok := m.(map[string]any)
			if !ok {
				continue
			}
			if sanitizeCacheControl(msg, provider) {
				modified = true
			}
			if blocks, ok := msg["content"].([]any); ok {
				for _, b := range blocks {
					block, ok := b.(map[string]any)
					if !ok {
						continue
					}
					if sanitizeCacheControl(block, provider) {
						modified = true
					}
				}
			}
		}
	}
	if blocks, ok := rawBody["system"].([]any); ok {
		for _, b := range blocks {
			block, ok := b.(map[string]any)
			if !ok {
				continue
			}
			if sanitizeCacheControl(block, provider) {
				modified = true
			}
		}
	}
	return modified
}

// sanitizeCacheControl removes block.cache_control.ttl when the provider does
// not support TTL passthrough. It reports whether the block was modified.
func sanitizeCacheControl(block map[string]any, provider string) bool {
	cc, ok := block["cache_control"].(map[string]any)
	if !ok {
		return false
	}
	ttlRaw, ok := cc["ttl"]
	if !ok {
		return false
	}
	if _, supported := promptCacheTTLFor(provider, parsePromptCacheTTL(ttlRaw)); supported {
		return false
	}
	delete(cc, "ttl")
	return true
}

// parsePromptCacheTTL converts a cache_control.ttl value to a duration. It
// accepts Go duration strings ("5m", "1h"), plain seconds ("300"), and numeric
// JSON values decoded as float64. Unparseable values yield 0.
func parsePromptCacheTTL(v any) time.Duration {
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0
		}
		if d, err := time.ParseDuration(s); err == nil {
			return d
		}
		if secs, err := strconv.Atoi(s); err == nil {
			return time.Duration(secs) * time.Second
		}
		return 0
	case float64:
		return time.Duration(t) * time.Second
	case int:
		return time.Duration(t) * time.Second
	case int64:
		return time.Duration(t) * time.Second
	default:
		return 0
	}
}
