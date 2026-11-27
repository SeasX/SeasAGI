package config

import "testing"

// 回归：modelTier 前缀匹配原先返回 map 遍历的首个命中，顺序随机，
// 导致 gpt-4o-mini-2024-xx 会在 gpt-4o(10) 与 gpt-4o-mini(5) 之间抖动。
// 现在必须稳定命中「最长前缀」。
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
