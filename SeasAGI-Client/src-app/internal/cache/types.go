// Package cache provides implementations of response caching and reasoning content caching.
//
// Status: experimental, not wired into the production path: the gateway and routing currently neither read nor write this package,
// and only this package's tests reference it across the repo. Do not attach it directly to the hot path as a "usable cache layer".
// Before reuse, the following must be added:
//  1. A persistent backend (currently only MemoryStore; data is lost on restart);
//  2. Cross-process/multi-instance consistency (when multiple gateways run, their caches are invisible to each other);
//  3. Metrics such as hit rate and savings wired to real billing (EstimatedSavings is currently always 0).
package cache

import (
	"time"
)

// CacheConfig is the cache config (experimental, not wired into the production path).
type CacheConfig struct {
	Enabled            bool `json:"enabled"`
	TTLSeconds         int  `json:"ttl_seconds"`
	MaxEntries         int  `json:"max_entries"`
	IdempotentWindowMs int  `json:"idempotent_window_ms"` // idempotency window
}

// CacheEntry is a cache entry.
type CacheEntry struct {
	Key       string    `json:"key"`
	Response  []byte    `json:"response"`
	CreatedAt time.Time `json:"created_at"`
	HitCount  int       `json:"hit_count"`
}

// CacheStats is cache statistics. EstimatedSavings is not yet wired to real billing and is always 0.
type CacheStats struct {
	TotalEntries     int     `json:"total_entries"`
	HitCount         int     `json:"hit_count"`
	MissCount        int     `json:"miss_count"`
	HitRate          float64 `json:"hit_rate"`
	EstimatedSavings float64 `json:"estimated_savings"` // estimated savings in USD
}

// Store is the cache storage interface.
type Store interface {
	Get(key string) (*CacheEntry, error)
	Set(key string, entry *CacheEntry) error
	Delete(key string) error
	Count() (int, error)
	Flush() error
}

// EvictableStore is an optional interface: supports evicting entries in least-recently-used order.
// Manager uses it to enforce the MaxEntries capacity limit; Stores that do not implement it cannot be forcibly trimmed.
type EvictableStore interface {
	// EvictOldest evicts the n least recently used entries and returns the number actually deleted.
	EvictOldest(n int) int
}

// ExpirableStore is an optional interface: supports purging expired entries by TTL.
type ExpirableStore interface {
	// PurgeExpired deletes entries created earlier than now-ttl and returns the number actually deleted.
	PurgeExpired(ttl time.Duration) int
}
