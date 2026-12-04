// Package responses 提供客户端本地的 Responses 续接绑定与后台任务存储。
//
// 设计边界：
//   - 只保存路由元数据（渠道 / 上游模型 / 逻辑模型），不保存 prompt 正文。
//   - 绑定默认 24h 过期，最多保留 5000 条，避免无限增长。
//   - 文件权限 0600，原子写入。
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
	// BindingTTL 是续接绑定的默认有效期。
	BindingTTL = 24 * time.Hour
	// defaultMaxBindings 限制本地绑定条数，超出时按创建时间淘汰最旧记录。
	defaultMaxBindings = 5000
)

// Binding 是某个 response id 与路由线路的对应关系。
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

// BindingStore 是并发安全的绑定存储。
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

// Put 写入或覆盖一条绑定。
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

// Get 返回未过期绑定；过期记录会被清理。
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

// Len 返回当前绑定条数（测试/诊断用）。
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
