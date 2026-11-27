package security

import (
	"crypto/sha256"
	"sync"
	"time"
)

// CachedEntity is the cache-safe projection of an Entity: only the span and
// label are retained. The raw matched text is never stored.
type CachedEntity struct {
	Label string `json:"label"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

// cacheEntry holds the span/label projection plus bookkeeping timestamps.
type cacheEntry struct {
	entities  []CachedEntity
	storedAt  time.Time
	expiresAt time.Time
}

// CacheStats reports cache activity.
type CacheStats struct {
	Hits      int `json:"hits"`
	Misses    int `json:"misses"`
	Evictions int `json:"evictions"`
	Size      int `json:"size"`
}

// DetectionCache caches detection results keyed by SHA-256(original text + rule
// version). Values contain only spans and labels, never the original text.
type DetectionCache struct {
	mu           sync.Mutex
	rulesVersion string
	ttl          time.Duration
	capacity     int
	now          func() time.Time
	entries      map[[sha256.Size]byte]cacheEntry
	hits         int
	misses       int
	evictions    int
}

// NewDetectionCache creates a cache scoped to the given rule version. ttl <= 0
// disables expiry; capacity <= 0 disables the size limit.
func NewDetectionCache(rulesVersion string, ttl time.Duration, capacity int) *DetectionCache {
	return &DetectionCache{
		rulesVersion: rulesVersion,
		ttl:          ttl,
		capacity:     capacity,
		now:          time.Now,
		entries:      make(map[[sha256.Size]byte]cacheEntry),
	}
}

// Key derives the cache key for the given text.
func (c *DetectionCache) Key(text string) [sha256.Size]byte {
	return sha256.Sum256([]byte(c.rulesVersion + "\x00" + text))
}

// Put stores the spans/labels of entities for the given text. The original text
// is used only to derive the key and is not retained.
func (c *DetectionCache) Put(text string, entities []Entity) {
	if c == nil {
		return
	}
	projected := make([]CachedEntity, 0, len(entities))
	for _, e := range entities {
		projected = append(projected, CachedEntity{Label: e.Label, Start: e.Start, End: e.End})
	}
	now := c.now()

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.capacity > 0 && len(c.entries) >= c.capacity {
		if _, exists := c.entries[c.Key(text)]; !exists {
			c.evictOldestLocked()
		}
	}
	entry := cacheEntry{entities: projected, storedAt: now}
	if c.ttl > 0 {
		entry.expiresAt = now.Add(c.ttl)
	}
	c.entries[c.Key(text)] = entry
}

// Get returns the cached spans/labels for the text. The second result is false
// on miss or expiry.
func (c *DetectionCache) Get(text string) ([]CachedEntity, bool) {
	if c == nil {
		return nil, false
	}
	key := c.Key(text)
	now := c.now()

	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		c.misses++
		return nil, false
	}
	if c.ttl > 0 && now.After(entry.expiresAt) {
		delete(c.entries, key)
		c.misses++
		return nil, false
	}
	c.hits++
	out := make([]CachedEntity, len(entry.entities))
	copy(out, entry.entities)
	return out, true
}

// Stats returns a snapshot of cache activity.
func (c *DetectionCache) Stats() CacheStats {
	if c == nil {
		return CacheStats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return CacheStats{
		Hits:      c.hits,
		Misses:    c.misses,
		Evictions: c.evictions,
		Size:      len(c.entries),
	}
}

// evictOldestLocked removes the least-recently-stored entry. The caller must
// hold c.mu.
func (c *DetectionCache) evictOldestLocked() {
	var oldestKey [sha256.Size]byte
	var oldest time.Time
	first := true
	for k, e := range c.entries {
		if first || e.storedAt.Before(oldest) {
			oldestKey, oldest, first = k, e.storedAt, false
		}
	}
	if !first {
		delete(c.entries, oldestKey)
		c.evictions++
	}
}
