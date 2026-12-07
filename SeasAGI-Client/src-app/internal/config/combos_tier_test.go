package config

import "testing"

// Regression: modelTier prefix matching previously returned the first map-iteration hit in random order,
// causing gpt-4o-mini-2024-xx to oscillate between gpt-4o(10) and gpt-4o-mini(5).
// It must now stably hit the "longest prefix".
func TestModelTierLongestPrefixIsDeterministic(t *testing.T) {
	for i := 0; i < 200; i++ {
		if got := modelTier("gpt-4o-mini-2024-07-18"); got != 5 {
			t.Fatalf("iteration %d: modelTier = %d, want 5 (longest prefix gpt-4o-mini)", i, got)
		}
	}
	if got := modelTier("claude-sonnet-5-20260101"); got != 11 {
		t.Fatalf("modelTier(claude-sonnet-5-20260101) = %d, want 11", got)
	}
}
