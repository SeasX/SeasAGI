package cache

import (
	"container/list"
	"sync"
	"time"
)

// MemoryStore is the in-memory cache store (LRU implementation).
//
// experimental: not wired into the production path; all entries are lost when the process exits. Before re-integrating,
// add a persistent backend and multi-instance consistency (see the package comment).
type MemoryStore struct {
	mu      sync.Mutex
	entries map[string]*list.Element // key → LRU node
	lru     *list.List               // front is most recently used, back is least recently used
}

// memoryItem is the item stored in the LRU list.
type memoryItem struct {
	key   string
	entry *CacheEntry
}

// NewMemoryStore creates an in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		entries: make(map[string]*list.Element),
		lru:     list.New(),
	}
}

func (s *MemoryStore) Get(key string) (*CacheEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	elem, ok := s.entries[key]
	if !ok {
		return nil, nil
	}
	// Promote to most recently used on hit to keep eviction order true LRU.
	s.lru.MoveToFront(elem)
	return elem.Value.(*memoryItem).entry, nil
}

func (s *MemoryStore) Set(key string, entry *CacheEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if elem, exists := s.entries[key]; exists {
		elem.Value.(*memoryItem).entry = entry
		s.lru.MoveToFront(elem)
		return nil
	}
	s.entries[key] = s.lru.PushFront(&memoryItem{key: key, entry: entry})
	return nil
}

func (s *MemoryStore) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if elem, ok := s.entries[key]; ok {
		s.lru.Remove(elem)
		delete(s.entries, key)
	}
	return nil
}

func (s *MemoryStore) Count() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries), nil
}

func (s *MemoryStore) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = make(map[string]*list.Element)
	s.lru.Init()
	return nil
}

// EvictOldest evicts the n least recently used entries and returns the number actually deleted.
func (s *MemoryStore) EvictOldest(n int) int {
	if n <= 0 {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	deleted := 0
	for deleted < n {
		elem := s.lru.Back()
		if elem == nil {
			break
		}
		item := elem.Value.(*memoryItem)
		s.lru.Remove(elem)
		delete(s.entries, item.key)
		deleted++
	}
	return deleted
}

// PurgeExpired deletes entries created earlier than now-ttl and returns the number actually deleted.
func (s *MemoryStore) PurgeExpired(ttl time.Duration) int {
	if ttl <= 0 {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	deleted := 0
	for key, elem := range s.entries {
		if now.Sub(elem.Value.(*memoryItem).entry.CreatedAt) > ttl {
			s.lru.Remove(elem)
			delete(s.entries, key)
			deleted++
		}
	}
	return deleted
}
