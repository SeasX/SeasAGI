// Package ctxcompact performs client-side session context compaction before a chat request is forwarded upstream.
//
// Two triggers mirror Freebuff's approach: the estimated prompt size exceeds a hard budget, or the upstream
// prompt cache is about to expire (a cheaper request is going to be a cache miss anyway, so compacting early is free).
// Compaction never removes messages and never rewrites the newest user turn, so the model still sees the current
// request verbatim; older user / assistant-tool content is replaced by a short marker and image blocks can be kept.
package ctxcompact

import (
	"encoding/json"
	"strconv"
	"unicode/utf8"
)

// Options controls when and how aggressively a request is compacted.
type Options struct {
	Enabled bool
	// MaxTokens is the estimated token budget above which older history is compacted.
	MaxTokens int
	// CacheExpired switches the second trigger on; CacheMaxTokens is the lower budget applied in that case.
	CacheExpired   bool
	CacheMaxTokens int
	// Per-role budgets cap how many estimated tokens of older history survive per role.
	UserBudget          int
	AssistantToolBudget int
	// KeepImages preserves image blocks while compacting their surrounding text.
	KeepImages bool
	// KeepRecent guarantees the trailing messages survive; the newest user turn always survives regardless.
	KeepRecent int
}

// Result describes one compaction pass.
type Result struct {
	Messages        []map[string]any
	OriginalTokens  int
	CompactedTokens int
	Summarized      int
	Compacted       bool
	// Trigger is "size", "cache" or "" when nothing was compacted.
	Trigger string
	// SavedPercent is 0-100, rounded down.
	SavedPercent int
}

const (
	defaultMaxTokens       = 120000
	defaultUserBudget      = 50000
	defaultAssistantBudget = 20000
	defaultKeepRecent      = 2
)

// Compact rewrites older messages in place and reports the estimated token delta.
// It is a no-op when disabled, when the prompt already fits the budget, or when there is nothing safe to compact.
func Compact(messages []map[string]any, opts Options) Result {
	res := Result{Messages: messages}
	if !opts.Enabled || len(messages) == 0 {
		return res
	}
	limit := opts.MaxTokens
	if limit <= 0 {
		limit = defaultMaxTokens
	}
	trigger := "size"
	if opts.CacheExpired && opts.CacheMaxTokens > 0 && opts.CacheMaxTokens < limit {
		// Cache expiry fires earlier than the hard size limit.
		limit = opts.CacheMaxTokens
		trigger = "cache"
	}
	total := estimateMessages(messages)
	res.OriginalTokens = total
	res.CompactedTokens = total
	if total <= limit {
		return res
	}

	// Everything from the newest user turn onwards is protected: that is the live request.
	protectFrom := len(messages) - opts.KeepRecent
	if opts.KeepRecent <= 0 {
		protectFrom = len(messages) - defaultKeepRecent
	}
	if protectFrom < 0 {
		protectFrom = 0
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if roleOf(messages[i]) == "user" {
			protectFrom = i
			break
		}
	}

	userBudget := opts.UserBudget
	if userBudget <= 0 {
		userBudget = defaultUserBudget
	}
	assistBudget := opts.AssistantToolBudget
	if assistBudget <= 0 {
		assistBudget = defaultAssistantBudget
	}

	// Walk backwards from the protected tail, so the oldest history is evicted first when a budget is exceeded.
	keep := make([]bool, len(messages))
	userUsed, assistUsed := 0, 0
	for i := protectFrom - 1; i >= 0; i-- {
		role := roleOf(messages[i])
		if role == "system" {
			keep[i] = true
			continue
		}
		cost := estimateMessage(messages[i])
		if role == "user" {
			if userUsed+cost <= userBudget {
				keep[i] = true
				userUsed += cost
			}
			continue
		}
		if assistUsed+cost <= assistBudget {
			keep[i] = true
			assistUsed += cost
		}
	}

	for i := 0; i < protectFrom && i < len(messages); i++ {
		if keep[i] {
			continue
		}
		if compactMessage(messages[i], opts.KeepImages) {
			res.Summarized++
		}
	}

	// The hard size limit wins over per-role budgets: while the estimate is still above the budget,
	// evict the oldest surviving history (system prompts and the protected tail are never touched).
	remaining := estimateMessages(messages)
	for remaining > limit {
		evicted := false
		for i := 0; i < protectFrom && i < len(messages); i++ {
			if !keep[i] || roleOf(messages[i]) == "system" {
				continue
			}
			before := estimateMessage(messages[i])
			if compactMessage(messages[i], opts.KeepImages) {
				res.Summarized++
				remaining -= before - estimateMessage(messages[i])
				evicted = true
			}
			keep[i] = false
			break
		}
		if !evicted {
			break
		}
	}

	res.CompactedTokens = estimateMessages(messages)
	if res.Summarized == 0 {
		res.CompactedTokens = res.OriginalTokens
		return res
	}
	res.Compacted = true
	res.Trigger = trigger
	if res.OriginalTokens > 0 {
		saved := res.OriginalTokens - res.CompactedTokens
		if saved > 0 {
			res.SavedPercent = saved * 100 / res.OriginalTokens
		}
	}
	return res
}

func roleOf(msg map[string]any) string {
	role, _ := msg["role"].(string)
	return role
}

// compactMessage replaces a message's text with a marker. Returns false when nothing changed.
// Assistant tool_calls are kept because tool messages reference them by id; dropping them would corrupt the request.
func compactMessage(msg map[string]any, keepImages bool) bool {
	role := roleOf(msg)
	switch content := msg["content"].(type) {
	case string:
		if content == "" {
			return false
		}
		msg["content"] = markerFor(role, len(content))
		return true
	case []any:
		kept := make([]any, 0, len(content)+1)
		changed := false
		for _, raw := range content {
			block, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if keepImages && isImageBlock(block) {
				kept = append(kept, block)
				continue
			}
			changed = true
		}
		if !changed {
			return false
		}
		kept = append(kept, map[string]any{"type": "text", "text": markerFor(role, estimateBlocksTokens(content))})
		msg["content"] = kept
		return true
	case []map[string]any:
		asAny := make([]any, len(content))
		for i, block := range content {
			asAny[i] = block
		}
		msg["content"] = asAny
		return compactMessage(msg, keepImages)
	default:
		// Some providers send structured content (e.g. Gemini parts) — leave it alone rather than risk breaking it.
		return false
	}
}

func isImageBlock(block map[string]any) bool {
	if t, _ := block["type"].(string); t == "image" || t == "image_url" || t == "input_image" {
		return true
	}
	if _, ok := block["image_url"]; ok {
		return true
	}
	if _, ok := block["inline_data"]; ok {
		return true
	}
	if _, ok := block["inlineData"]; ok {
		return true
	}
	return false
}

func markerFor(role string, size int) string {
	s := strconv.Itoa(size)
	switch role {
	case "tool", "function":
		return "[SeasAGI compacted earlier tool output: " + s + " chars omitted]"
	case "assistant":
		return "[SeasAGI compacted earlier assistant message: " + s + " chars omitted]"
	default:
		return "[SeasAGI compacted earlier user message: " + s + " chars omitted]"
	}
}

func estimateMessages(messages []map[string]any) int {
	total := 0
	for _, msg := range messages {
		total += estimateMessage(msg)
	}
	return total
}

func estimateMessage(msg map[string]any) int {
	total := 4 // per-message envelope overhead
	switch content := msg["content"].(type) {
	case string:
		total += estimateTextTokens(content)
	case []any:
		total += estimateBlocksTokens(content)
	case []map[string]any:
		asAny := make([]any, len(content))
		for i, block := range content {
			asAny[i] = block
		}
		total += estimateBlocksTokens(asAny)
	}
	if calls, ok := msg["tool_calls"].([]any); ok && len(calls) > 0 {
		if raw, err := json.Marshal(calls); err == nil {
			total += estimateTextTokens(string(raw))
		}
	}
	return total
}

func estimateBlocksTokens(blocks []any) int {
	total := 0
	for _, raw := range blocks {
		block, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if isImageBlock(block) {
			// Image payloads are not sent as text tokens; a fixed allowance keeps estimates stable.
			total += 256
			continue
		}
		if text, ok := block["text"].(string); ok {
			total += estimateTextTokens(text)
		}
	}
	return total
}

// estimateTextTokens approximates tokens: ASCII costs ~1 token per 4 runes, CJK costs ~1 token per rune.
func estimateTextTokens(text string) int {
	if text == "" {
		return 0
	}
	ascii, wide := 0, 0
	for _, r := range text {
		if r < utf8.RuneSelf {
			ascii++
		} else {
			wide++
		}
	}
	tokens := (ascii + 3) / 4
	return tokens + wide
}
