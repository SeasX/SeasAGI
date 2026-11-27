package security

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestDetectionCacheDoesNotStoreRawText(t *testing.T) {
	raw := "card 4111111111111111 phone 13800138000"
	entities := DetectEntities(raw)
	if len(entities) != 2 {
		t.Fatalf("expected 2 entities, got %+v", entities)
	}

	cache := NewDetectionCache(EntityRulesVersion, time.Minute, 8)
	cache.Put(raw, entities)

	cache.mu.Lock()
	dump := fmt.Sprintf("%+v", cache.entries)
	cache.mu.Unlock()

	for _, sensitive := range []string{raw, "4111111111111111", "13800138000"} {
		if strings.Contains(dump, sensitive) {
			t.Fatalf("cache must not retain %q, got %q", sensitive, dump)
		}
	}

	cached, ok := cache.Get(raw)
	if !ok {
		t.Fatal("expected cache hit")
	}
	if len(cached) != len(entities) {
		t.Fatalf("cached entities = %+v, want %d", cached, len(entities))
	}
	for i, ce := range cached {
		if ce.Label != entities[i].Label || ce.Start != entities[i].Start || ce.End != entities[i].End {
			t.Errorf("cached[%d] = %+v, want label/span of %+v", i, ce, entities[i])
		}
	}
}

func TestDetectionCacheHitStats(t *testing.T) {
	cache := NewDetectionCache(EntityRulesVersion, time.Minute, 8)
	raw := "call 13800138000"

	if _, ok := cache.Get(raw); ok {
		t.Fatal("expected miss on empty cache")
	}
	cache.Put(raw, DetectEntities(raw))
	if _, ok := cache.Get(raw); !ok {
		t.Fatal("expected hit after Put")
	}
	if _, ok := cache.Get(raw); !ok {
		t.Fatal("expected second hit")
	}

	stats := cache.Stats()
	if stats.Hits != 2 {
		t.Errorf("hits = %d, want 2", stats.Hits)
	}
	if stats.Misses != 1 {
		t.Errorf("misses = %d, want 1", stats.Misses)
	}
	if stats.Size != 1 {
		t.Errorf("size = %d, want 1", stats.Size)
	}
}

func TestDetectionCacheKeyedByRuleVersion(t *testing.T) {
	old := NewDetectionCache("rules-v1", time.Minute, 8)
	raw := "call 13800138000"
	old.Put(raw, DetectEntities(raw))

	newer := NewDetectionCache("rules-v2", time.Minute, 8)
	if _, ok := newer.Get(raw); ok {
		t.Fatal("cache must be scoped to the rule version")
	}
}

func TestDetectionCacheTTL(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cache := NewDetectionCache(EntityRulesVersion, time.Minute, 8)
	cache.now = func() time.Time { return now }

	raw := "call 13800138000"
	cache.Put(raw, DetectEntities(raw))

	now = now.Add(59 * time.Second)
	if _, ok := cache.Get(raw); !ok {
		t.Fatal("expected hit inside TTL")
	}

	now = now.Add(2 * time.Second)
	if _, ok := cache.Get(raw); ok {
		t.Fatal("expected miss after TTL expiry")
	}
	stats := cache.Stats()
	if stats.Size != 0 {
		t.Errorf("expired entry should be evicted, size = %d", stats.Size)
	}
	if stats.Misses != 1 {
		t.Errorf("misses = %d, want 1", stats.Misses)
	}
}

func TestDetectionCacheCapacity(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cache := NewDetectionCache(EntityRulesVersion, 0, 2)
	cache.now = func() time.Time { return now }

	cache.Put("one", []Entity{{Label: LabelPhoneCN, Start: 0, End: 3, Replacement: "[PHONE]"}})
	now = now.Add(time.Second)
	cache.Put("two", []Entity{{Label: LabelPhoneCN, Start: 0, End: 3, Replacement: "[PHONE]"}})
	now = now.Add(time.Second)
	cache.Put("three", []Entity{{Label: LabelPhoneCN, Start: 0, End: 3, Replacement: "[PHONE]"}})

	stats := cache.Stats()
	if stats.Size != 2 {
		t.Errorf("size = %d, want 2", stats.Size)
	}
	if stats.Evictions != 1 {
		t.Errorf("evictions = %d, want 1", stats.Evictions)
	}
	if _, ok := cache.Get("one"); ok {
		t.Error("oldest entry should have been evicted")
	}
}

func TestGuardedDetectorTimeoutFailsClosed(t *testing.T) {
	d := NewGuardedDetector(nil, 10*time.Millisecond, FailClosed)
	d.SetDetectFunc(func(string) ([]Entity, error) {
		time.Sleep(200 * time.Millisecond)
		return nil, nil
	})

	decision := d.Scan("call 13800138000")
	if decision.Allowed {
		t.Fatal("timeout must deny (fail-closed)")
	}
	if decision.Status != StatusTimeout {
		t.Errorf("status = %q, want %q", decision.Status, StatusTimeout)
	}
	if decision.Error == "" {
		t.Error("expected timeout error message")
	}
}

func TestGuardedDetectorErrorFailsClosed(t *testing.T) {
	d := NewGuardedDetector(nil, time.Second, "") // empty policy defaults to fail-closed
	d.SetDetectFunc(func(string) ([]Entity, error) {
		return nil, errors.New("detector exploded")
	})

	decision := d.Scan("call 13800138000")
	if decision.Allowed {
		t.Fatal("internal error must deny (fail-closed)")
	}
	if decision.Status != StatusError {
		t.Errorf("status = %q, want %q", decision.Status, StatusError)
	}
	if !strings.Contains(decision.Error, "detector exploded") {
		t.Errorf("error = %q, want it to contain the injected error", decision.Error)
	}
}

func TestGuardedDetectorPanicFailsClosed(t *testing.T) {
	d := NewGuardedDetector(nil, time.Second, FailClosed)
	d.SetDetectFunc(func(string) ([]Entity, error) {
		panic("boom")
	})

	decision := d.Scan("call 13800138000")
	if decision.Allowed {
		t.Fatal("panic must deny (fail-closed)")
	}
	if decision.Status != StatusError {
		t.Errorf("status = %q, want %q", decision.Status, StatusError)
	}
}

func TestGuardedDetectorSuccessAndCache(t *testing.T) {
	cache := NewDetectionCache(EntityRulesVersion, time.Minute, 8)
	d := NewGuardedDetector(cache, time.Second, FailClosed)

	input := "pay 4111111111111111"
	first := d.Scan(input)
	if !first.Allowed || first.Status != StatusOK {
		t.Fatalf("first scan = %+v, want allowed/ok", first)
	}
	if len(first.Entities) != 1 || first.Entities[0].Label != LabelCreditCard {
		t.Fatalf("unexpected entities: %+v", first.Entities)
	}

	second := d.Scan(input)
	if !second.Allowed || second.Status != StatusCached {
		t.Fatalf("second scan = %+v, want allowed/cached", second)
	}
	if len(second.Entities) != 1 || second.Entities[0].Replacement != first.Entities[0].Replacement {
		t.Errorf("cached entities should rebuild the same replacement: %+v vs %+v", second.Entities, first.Entities)
	}
	if stats := cache.Stats(); stats.Hits != 1 {
		t.Errorf("cache hits = %d, want 1", stats.Hits)
	}
}
