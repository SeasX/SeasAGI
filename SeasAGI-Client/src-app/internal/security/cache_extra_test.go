package security

import (
	"testing"
	"time"
)

// nil 接收者的 Put/Get/Stats 应安全返回。
func TestDetectionCacheNilReceiver(t *testing.T) {
	var c *DetectionCache
	c.Put("x", nil)
	if _, ok := c.Get("x"); ok {
		t.Fatal("nil cache 的 Get 应返回 miss")
	}
	if stats := c.Stats(); stats != (CacheStats{}) {
		t.Fatalf("nil cache 的 Stats 应为零值, got %+v", stats)
	}
}

// 容量已满时覆盖已存在的 key 不应触发淘汰。
func TestDetectionCachePutExistingKeyAtCapacity(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cache := NewDetectionCache(EntityRulesVersion, 0, 1)
	cache.now = func() time.Time { return now }

	cache.Put("one", []Entity{{Label: LabelPhoneCN, Start: 0, End: 3}})
	cache.Put("one", []Entity{{Label: LabelPhoneCN, Start: 0, End: 3}}) // 同 key，容量已满

	stats := cache.Stats()
	if stats.Size != 1 {
		t.Errorf("size = %d, want 1", stats.Size)
	}
	if stats.Evictions != 0 {
		t.Errorf("覆盖已存在 key 不应淘汰, evictions = %d", stats.Evictions)
	}
}
