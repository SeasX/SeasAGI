package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"
)

// Manager is the cache manager.
//
// experimental: not wired into the production path (the gateway does not call this package). Before reuse, confirm that
// Store implements EvictableStore (otherwise MaxEntries cannot be enforced), and add persistence
// and multi-instance consistency; see the package comment.
type Manager struct {
	mu            sync.Mutex
	store         Store
	config        CacheConfig
	stats         CacheStats
	idempotentMu  sync.Mutex
	idempotentMap map[string]int64 // key → timestamp ms
}

// NewManager creates a cache manager.
// MaxEntries enforces a real capacity limit (LRU) through the Store's EvictableStore implementation.
func NewManager(store Store, cfg CacheConfig) *Manager {
	if cfg.TTLSeconds <= 0 {
		cfg.TTLSeconds = 300 // default 5 minutes
	}
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = 1000
	}
	if cfg.IdempotentWindowMs <= 0 {
		cfg.IdempotentWindowMs = 5000
	}
	return &Manager{
		store:         store,
		config:        cfg,
		idempotentMap: make(map[string]int64),
	}
}

// GenerateKey generates a cache key from the request params
func GenerateKey(model string, messages []map[string]any, params map[string]any) string {
	h := sha256.New()
	h.Write([]byte(model))
	h.Write([]byte("|"))
	msgsJSON, _ := json.Marshal(messages)
	h.Write(msgsJSON)
	h.Write([]byte("|"))
	paramsJSON, _ := json.Marshal(params)
	h.Write(paramsJSON)
	return hex.EncodeToString(h.Sum(nil))
}

// Get queries the cache
func (m *Manager) Get(key string) (*CacheEntry, bool) {
	if !m.config.Enabled {
		return nil, false
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	entry, err := m.store.Get(key)
	if err != nil || entry == nil {
		m.stats.MissCount++
		m.updateHitRate()
		return nil, false
	}

	// TTL check
	if time.Since(entry.CreatedAt) > time.Duration(m.config.TTLSeconds)*time.Second {
		_ = m.store.Delete(key)
		m.stats.MissCount++
		m.updateHitRate()
		return nil, false
	}

	entry.HitCount++
	_ = m.store.Set(key, entry)
	m.stats.HitCount++
	m.updateHitRate()
	return entry, true
}

// Set writes to the cache
func (m *Manager) Set(key string, response []byte) {
	if !m.config.Enabled {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	// Evict by LRU when exceeding the max entries to ensure the capacity limit takes effect.
	count, _ := m.store.Count()
	if count >= m.config.MaxEntries {
		m.evictOldest(count - m.config.MaxEntries + 1)
	}

	_ = m.store.Set(key, &CacheEntry{
		Key:       key,
		Response:  response,
		CreatedAt: time.Now(),
	})
}

// Flush clears the cache
func (m *Manager) Flush() {
	m.mu.Lock()
	defer m.mu.Unlock()
	_ = m.store.Flush()
	m.stats = CacheStats{}
}

// GetStats gets statistics
func (m *Manager) GetStats() CacheStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	count, _ := m.store.Count()
	m.stats.TotalEntries = count
	return m.stats
}

// Cleanup purges expired entries (requires Store to implement ExpirableStore).
func (m *Manager) Cleanup() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if expirable, ok := m.store.(ExpirableStore); ok {
		expirable.PurgeExpired(time.Duration(m.config.TTLSeconds) * time.Second)
	}
}

// IsIdempotentHit checks whether a request repeats within the idempotency window
func (m *Manager) IsIdempotentHit(key string) bool {
	if !m.config.Enabled || m.config.IdempotentWindowMs <= 0 {
		return false
	}

	m.idempotentMu.Lock()
	defer m.idempotentMu.Unlock()

	now := time.Now().UnixMilli()
	window := int64(m.config.IdempotentWindowMs)

	// Purge expired entries
	for k, ts := range m.idempotentMap {
		if now-ts > window {
			delete(m.idempotentMap, k)
		}
	}

	if ts, ok := m.idempotentMap[key]; ok {
		if now-ts < window {
			return true
		}
	}

	m.idempotentMap[key] = now
	return false
}

// updateHitRate updates the hit rate
func (m *Manager) updateHitRate() {
	total := m.stats.HitCount + m.stats.MissCount
	if total > 0 {
		m.stats.HitRate = float64(m.stats.HitCount) / float64(total) * 100
	}
}

// evictOldest evicts the n least recently used entries (implemented by Store; cannot trim if unsupported).
func (m *Manager) evictOldest(n int) {
	if n <= 0 {
		return
	}
	if evictable, ok := m.store.(EvictableStore); ok {
		evictable.EvictOldest(n)
	}
}
