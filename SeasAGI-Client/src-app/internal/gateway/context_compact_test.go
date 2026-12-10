package gateway

import (
	"strings"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/ctxcompact"
)

func compactionMessages(text int) []map[string]any {
	return []map[string]any{
		{"role": "system", "content": "keep me"},
		{"role": "user", "content": strings.Repeat("a", text)},
		{"role": "assistant", "content": strings.Repeat("b", text)},
		{"role": "user", "content": "current request"},
	}
}

func TestApplyContextCompactionDisabled(t *testing.T) {
	svc := &Service{}
	msgs := compactionMessages(4000)
	got := svc.applyContextCompaction(msgs)
	if got[1]["content"] != msgs[1]["content"] {
		t.Fatal("disabled compaction must not rewrite messages")
	}
	if stats := svc.GetContextCompactStats(); stats.Passes != 0 {
		t.Fatalf("passes = %d, want 0", stats.Passes)
	}
}

func TestApplyContextCompactionSizeTrigger(t *testing.T) {
	svc := &Service{compactOpts: ctxcompact.Options{Enabled: true, MaxTokens: 100}}
	svc.applyContextCompaction(compactionMessages(4000))
	stats := svc.GetContextCompactStats()
	if stats.Passes != 1 {
		t.Fatalf("passes = %d, want 1", stats.Passes)
	}
	if stats.Summarized == 0 || stats.TokensSaved == 0 {
		t.Fatalf("stats not recorded: %+v", stats)
	}
	if stats.LastSavedPct <= 0 {
		t.Fatalf("last saved percent = %d, want > 0", stats.LastSavedPct)
	}
}

func TestApplyContextCompactionCacheTrigger(t *testing.T) {
	svc := &Service{}
	svc.SetContextCompactConfig(true, 3000, 0, 0)
	// Pretend the previous request was long ago: the cache path halves the budget (1500 < ~2000 tokens < 3000).
	svc.lastChatAt = time.Now().Add(-10 * time.Minute)
	msgs := compactionMessages(4000)
	svc.applyContextCompaction(msgs)
	if stats := svc.GetContextCompactStats(); stats.Passes != 1 {
		t.Fatalf("cache-expired request should compact, got %+v", stats)
	}
}

func TestCompactOptionsFromConfig(t *testing.T) {
	opts := compactOptionsFromConfig(config.AppConfig{
		ContextCompactEnabled:    true,
		ContextCompactMaxTokens:  90000,
		ContextCompactUserTokens: 40000,
		ContextCompactToolTokens: 15000,
	})
	if !opts.Enabled || opts.MaxTokens != 90000 || opts.UserBudget != 40000 || opts.AssistantToolBudget != 15000 {
		t.Fatalf("unexpected options: %+v", opts)
	}
	if !opts.KeepImages {
		t.Fatal("images must be preserved by default")
	}
}
