// Package responses provides client-local Responses continuation bindings and background job storage.
//
// Design boundaries:
//   - Only routing metadata (channel / upstream model / logical model) is stored, not the prompt body.
//   - Bindings expire after 24h by default and keep at most 5000 entries, avoiding unbounded growth.
//   - File permissions 0600, atomic writes.
package responses

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	// BindingTTL is the default validity period of a continuation binding.
	BindingTTL = 24 * time.Hour
	// defaultMaxBindings limits the number of local bindings; when exceeded, the oldest records are evicted by creation time.
	defaultMaxBindings = 5000
)

// Binding is the mapping between a response id and a routing line.
type Binding struct {
	ResponseID    string `json:"response_id"`
	ChannelID     string `json:"channel_id"`
	UpstreamModel string `json:"upstream_model"`
	Model         string `json:"model"`
	CreatedAt     string `json:"created_at"`
	ExpiresAt     string `json:"expires_at"`
}

type bindingFile struct {
	Items []Binding `json:"items"`
}

// BindingStore is a concurrency-safe binding store.
type BindingStore struct {
	mu    sync.Mutex
	path  string
	items map[string]Binding
	ttl   time.Duration
	max   int
}

func NewBindingStore(path string) *BindingStore {
	store := &BindingStore{
		path:  path,
		items: make(map[string]Binding),
		ttl:   BindingTTL,
		max:   defaultMaxBindings,
	}
	store.load()
	return store
}

// Put writes or overwrites a binding.
func (s *BindingStore) Put(binding Binding) {
	if s == nil || binding.ResponseID == "" || binding.ChannelID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	if binding.CreatedAt == "" {
		binding.CreatedAt = now.Format(time.RFC3339)
	}
	if binding.ExpiresAt == "" {
		binding.ExpiresAt = now.Add(s.ttl).Format(time.RFC3339)
	}
	s.items[binding.ResponseID] = binding
	s.pruneLocked(now)
	s.persistLocked()
}

// Get returns a non-expired binding; expired records are cleaned up.
func (s *BindingStore) Get(responseID string) (Binding, bool) {
	if s == nil || responseID == "" {
		return Binding{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	binding, ok := s.items[responseID]
	if !ok {
		return Binding{}, false
	}
	if expired(binding.ExpiresAt, time.Now().UTC()) {
		delete(s.items, responseID)
		s.persistLocked()
		return Binding{}, false
	}
	return binding, true
}

// Len returns the current binding count (for tests/diagnostics).
func (s *BindingStore) Len() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.items)
}

func (s *BindingStore) pruneLocked(now time.Time) {
	for id, binding := range s.items {
		if expired(binding.ExpiresAt, now) {
			delete(s.items, id)
		}
	}
	if len(s.items) <= s.max {
		return
	}
	type item struct {
		id      string
		created string
	}
	list := make([]item, 0, len(s.items))
	for id, binding := range s.items {
		list = append(list, item{id: id, created: binding.CreatedAt})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].created < list[j].created })
	for i := 0; i < len(list)-s.max; i++ {
		delete(s.items, list[i].id)
	}
}

func (s *BindingStore) load() {
	if s.path == "" {
		return
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var file bindingFile
	if err := json.Unmarshal(data, &file); err != nil {
		return
	}
	now := time.Now().UTC()
	for _, binding := range file.Items {
		if binding.ResponseID == "" || expired(binding.ExpiresAt, now) {
			continue
		}
		s.items[binding.ResponseID] = binding
	}
}

func (s *BindingStore) persistLocked() {
	if s.path == "" {
		return
	}
	file := bindingFile{Items: make([]Binding, 0, len(s.items))}
	for _, binding := range s.items {
		file.Items = append(file.Items, binding)
	}
	raw, err := json.Marshal(file)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, s.path)
}

func expired(raw string, now time.Time) bool {
	if raw == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return true
	}
	return now.After(t)
}
