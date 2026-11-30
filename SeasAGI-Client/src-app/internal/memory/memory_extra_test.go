package memory

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// errStore 是一个所有操作都失败的 MemoryStore，用于覆盖内存实现中
// 永远触发不到的 error 分支。
type errStore struct{ err error }

func (e *errStore) Store(*MemoryEntry) error                    { return e.err }
func (e *errStore) Retrieve(string, int) ([]MemoryEntry, error) { return nil, e.err }
func (e *errStore) List() ([]MemoryEntry, error)                { return nil, e.err }
func (e *errStore) Delete(string) error                         { return e.err }
func (e *errStore) Cleanup(time.Duration) error                 { return e.err }

// captureStore 记录 Cleanup 收到的 TTL，用于断言 Manager.Cleanup 的换算。
type captureStore struct {
	entries []MemoryEntry
	ttl     time.Duration
}

func (c *captureStore) Store(entry *MemoryEntry) error {
	c.entries = append(c.entries, *entry)
	return nil
}
func (c *captureStore) Retrieve(string, int) ([]MemoryEntry, error) {
	return c.entries, nil
}
func (c *captureStore) List() ([]MemoryEntry, error) { return c.entries, nil }
func (c *captureStore) Delete(string) error          { return nil }
func (c *captureStore) Cleanup(ttl time.Duration) error {
	c.ttl = ttl
	return nil
}

// --- Manager ---

// 提取到 preference 后写入失败应向上返回错误。
func TestManagerExtractStoreErrorPreference(t *testing.T) {
	mgr := NewManager(&errStore{err: errors.New("store failed")}, MemoryConfig{Enabled: true})
	messages := []map[string]any{
		{"role": "user", "content": "I prefer Go"},
	}
	if err := mgr.ExtractAndStore(messages, "session-1"); err == nil {
		t.Error("expected store error to propagate from preference")
	}
}

// 提取到 instruction 后写入失败应向上返回错误。
func TestManagerExtractStoreErrorInstruction(t *testing.T) {
	mgr := NewManager(&errStore{err: errors.New("store failed")}, MemoryConfig{Enabled: true})
	messages := []map[string]any{
		{"role": "user", "content": "Always reply in English"},
	}
	if err := mgr.ExtractAndStore(messages, "session-1"); err == nil {
		t.Error("expected store error to propagate from instruction")
	}
}

// 提取到 fact 后写入失败应向上返回错误。
func TestManagerExtractStoreErrorFact(t *testing.T) {
	mgr := NewManager(&errStore{err: errors.New("store failed")}, MemoryConfig{Enabled: true})
	long := strings.Repeat("This is a sentence. ", 10) // >100 字符且包含 "is"
	messages := []map[string]any{
		{"role": "assistant", "content": long},
	}
	if err := mgr.ExtractAndStore(messages, "session-1"); err == nil {
		t.Error("expected store error to propagate from fact")
	}
}

// 无法提取任何内容的会话不应产生记忆。
func TestManagerExtractSkipsIrrelevantMessages(t *testing.T) {
	mgr := NewManager(NewInMemoryStore(), MemoryConfig{Enabled: true})
	messages := []map[string]any{
		{"role": "user", "content": ""},              // 空内容，跳过
		{"role": "user", "content": "just chatting"}, // 无可提取模式
		{"role": "system", "content": "system note"}, // 非 user/assistant
		{"role": "assistant", "content": 12345},      // 非字符串内容，按空处理
		{"role": "tool", "content": "tool output"},   // 非 user/assistant
	}
	if err := mgr.ExtractAndStore(messages, "session-1"); err != nil {
		t.Fatalf("ExtractAndStore: %v", err)
	}
	entries, _ := mgr.ListMemories()
	if len(entries) != 0 {
		t.Errorf("expected 0 entries, got %d", len(entries))
	}
}

// RetrieveAndInject 在底层检索出错时应原样返回消息。
func TestManagerRetrieveAndInjectStoreError(t *testing.T) {
	mgr := NewManager(&errStore{err: errors.New("retrieve failed")}, MemoryConfig{Enabled: true})
	messages := []map[string]any{{"role": "system", "content": "hi"}}

	out, err := mgr.RetrieveAndInject(messages, "query")
	if err != nil {
		t.Fatalf("RetrieveAndInject: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected messages unchanged, got %d", len(out))
	}
}

// 禁用时 RetrieveAndInject 应原样返回消息。
func TestManagerRetrieveAndInjectDisabled(t *testing.T) {
	mgr := NewManager(NewInMemoryStore(), MemoryConfig{Enabled: false})
	messages := []map[string]any{{"role": "user", "content": "hi"}}

	out, err := mgr.RetrieveAndInject(messages, "hi")
	if err != nil {
		t.Fatalf("RetrieveAndInject: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected messages unchanged, got %d", len(out))
	}
}

// 已有 system 消息且 content 不是字符串时，不应新增 system 消息。
func TestManagerRetrieveAndInjectNonStringSystemContent(t *testing.T) {
	store := NewInMemoryStore()
	store.Store(&MemoryEntry{Content: "memory about mem", Relevance: 1})
	mgr := NewManager(store, MemoryConfig{Enabled: true, InjectionCount: 5})
	messages := []map[string]any{
		{"role": "system", "content": []string{"not", "a", "string"}},
	}

	out, err := mgr.RetrieveAndInject(messages, "mem")
	if err != nil {
		t.Fatalf("RetrieveAndInject: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected 1 message (no injection), got %d", len(out))
	}
}

// 禁用时 AddMemory 不应写库。
func TestManagerAddMemoryDisabled(t *testing.T) {
	mgr := NewManager(NewInMemoryStore(), MemoryConfig{Enabled: false})
	if err := mgr.AddMemory("should not persist", "fact"); err != nil {
		t.Fatalf("AddMemory: %v", err)
	}
	entries, _ := mgr.ListMemories()
	if len(entries) != 0 {
		t.Errorf("expected 0 entries when disabled, got %d", len(entries))
	}
}

// Cleanup 应把 TTLHours 换算为 time.Duration 传给 store。
func TestManagerCleanup(t *testing.T) {
	store := &captureStore{}
	mgr := NewManager(store, MemoryConfig{Enabled: true, TTLHours: 3})

	mgr.Cleanup()

	if store.ttl != 3*time.Hour {
		t.Errorf("expected ttl 3h, got %v", store.ttl)
	}
}

// extractFact 的各分支。
func TestExtractFact(t *testing.T) {
	if e := extractFact("too short"); e != nil {
		t.Errorf("short content should not be a fact, got %#v", e)
	}

	longNoVerb := strings.Repeat("x", 150)
	if e := extractFact(longNoVerb); e != nil {
		t.Errorf("long content without a be-verb should not be a fact, got %#v", e)
	}

	longish := "This is " + strings.Repeat("y", 150) // >100 且 <200
	e := extractFact(longish)
	if e == nil || e.Category != "fact" || e.Content != longish {
		t.Errorf("expected fact for %d-char content, got %#v", len(longish), e)
	}

	long := "It is " + strings.Repeat("z", 300) // >200，应被截断
	e2 := extractFact(long)
	if e2 == nil {
		t.Fatal("expected fact for long content")
	}
	if len(e2.Content) != 203 || !strings.HasSuffix(e2.Content, "...") {
		t.Errorf("expected truncated 203-char fact, got len=%d", len(e2.Content))
	}
}

// --- InMemoryStore ---

// query 包含 content 时也应命中（Contains 的反向匹配）。
func TestInMemoryStoreRetrieveQueryContainsContent(t *testing.T) {
	store := NewInMemoryStore()
	store.Store(&MemoryEntry{Content: "Go", Relevance: 0.5})

	results, err := store.Retrieve("I really love Go today", 0)
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result, got %d", len(results))
	}
}

// limit 应截断结果并按 relevance 降序排列。
func TestInMemoryStoreRetrieveLimitAndSort(t *testing.T) {
	store := NewInMemoryStore()
	store.Store(&MemoryEntry{Content: "match one", Relevance: 0.9})
	store.Store(&MemoryEntry{Content: "match two", Relevance: 0.8})
	store.Store(&MemoryEntry{Content: "match three", Relevance: 0.7})

	results, err := store.Retrieve("match", 2)
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	if results[0].Relevance < results[1].Relevance {
		t.Errorf("results not sorted by relevance: %v, %v", results[0].Relevance, results[1].Relevance)
	}
}

// Cleanup 应删除过期条目、保留未过期条目。
func TestInMemoryStoreCleanup(t *testing.T) {
	store := NewInMemoryStore()
	old := &MemoryEntry{Content: "old"}
	store.Store(old)

	store.mu.Lock()
	store.entries[old.ID].CreatedAt = time.Now().Add(-2 * time.Hour)
	store.mu.Unlock()

	store.Store(&MemoryEntry{Content: "fresh"})

	if err := store.Cleanup(time.Hour); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	entries, _ := store.List()
	if len(entries) != 1 || entries[0].Content != "fresh" {
		t.Fatalf("expected only the fresh entry to remain, got %#v", entries)
	}
}

// intToStr 覆盖 0 与非 0 两条分支。
func TestIntToStr(t *testing.T) {
	cases := map[int]string{0: "0", 1: "1", 123: "123", 1000000: "1000000"}
	for n, want := range cases {
		if got := intToStr(n); got != want {
			t.Errorf("intToStr(%d) = %q, want %q", n, got, want)
		}
	}
}

// --- ScopedStore ---

// Store 默认写入当前 agent scope，List 返回全部条目。
func TestScopedStoreStoreAndList(t *testing.T) {
	store := NewScopedStore("agent-1", "proj-1")
	if err := store.Store(&MemoryEntry{Content: "a", Relevance: 0.1}); err != nil {
		t.Fatalf("Store: %v", err)
	}
	if err := store.Store(&MemoryEntry{Content: "b", Relevance: 0.2}); err != nil {
		t.Fatalf("Store: %v", err)
	}

	list, err := store.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(list))
	}
}

// Cleanup 删除过期条目。
func TestScopedStoreCleanup(t *testing.T) {
	store := NewScopedStore("agent-1", "proj-1")
	old := &MemoryEntry{Content: "old"}
	store.Store(old)

	store.mu.Lock()
	store.entries[scopeKey(ScopeAgent, "agent-1", old.ID)].CreatedAt = time.Now().Add(-3 * time.Hour)
	store.mu.Unlock()

	store.Store(&MemoryEntry{Content: "new"})

	if err := store.Cleanup(time.Hour); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	list, _ := store.List()
	if len(list) != 1 || list[0].Content != "new" {
		t.Fatalf("expected only the new entry, got %#v", list)
	}
}

// StoreInScope 传入 nil entry 应返回错误。
func TestScopedStoreStoreNilEntry(t *testing.T) {
	store := NewScopedStore("agent-1", "proj-1")
	if err := store.StoreInScope(ScopeAgent, nil); err == nil {
		t.Error("expected error for nil entry")
	}
}

// StoreInScope 传入非法 scope 应返回错误。
func TestScopedStoreStoreInvalidScope(t *testing.T) {
	store := NewScopedStore("agent-1", "proj-1")
	if err := store.StoreInScope("bogus", &MemoryEntry{Content: "x"}); !errors.Is(err, ErrInvalidScope) {
		t.Errorf("expected ErrInvalidScope, got %v", err)
	}
}

// SearchByKeyword 的 limit 截断、category 匹配与排序。
func TestScopedStoreSearchLimitCategorySort(t *testing.T) {
	store := NewScopedStore("agent-1", "proj-1")
	store.StoreInScope(ScopeAgent, &MemoryEntry{Content: "alpha", Category: "preference", Relevance: 0.5})
	store.StoreInScope(ScopeAgent, &MemoryEntry{Content: "beta", Category: "fact", Relevance: 0.9})
	store.StoreInScope(ScopeAgent, &MemoryEntry{Content: "gamma", Category: "fact", Relevance: 0.7})

	// category 命中（content 不含 "fact"）。
	byCategory, err := store.SearchByKeyword(ScopeAgent, "fact", 0)
	if err != nil {
		t.Fatalf("SearchByKeyword: %v", err)
	}
	if len(byCategory) != 2 {
		t.Fatalf("expected 2 category matches, got %d", len(byCategory))
	}

	// limit 截断 + relevance 降序。
	limited, err := store.SearchByKeyword(ScopeAgent, "", 2)
	if err != nil {
		t.Fatalf("SearchByKeyword: %v", err)
	}
	if len(limited) != 2 {
		t.Fatalf("expected 2 results, got %d", len(limited))
	}
	if limited[0].Content != "beta" || limited[1].Content != "gamma" {
		t.Errorf("expected [beta gamma] ordered by relevance, got [%s %s]", limited[0].Content, limited[1].Content)
	}
}

// sortScoped 在 relevance 相同时按 CreatedAt 降序。
func TestSortScopedTieBreaksByCreatedAt(t *testing.T) {
	store := NewScopedStore("agent-1", "proj-1")
	older := &MemoryEntry{Content: "older", Relevance: 0.5}
	store.StoreInScope(ScopeAgent, older)
	newer := &MemoryEntry{Content: "newer", Relevance: 0.5}
	store.StoreInScope(ScopeAgent, newer)

	store.mu.Lock()
	store.entries[scopeKey(ScopeAgent, "agent-1", older.ID)].CreatedAt = time.Now().Add(-time.Hour)
	store.entries[scopeKey(ScopeAgent, "agent-1", newer.ID)].CreatedAt = time.Now()
	store.mu.Unlock()

	results, err := store.SearchByKeyword(ScopeAgent, "", 0)
	if err != nil {
		t.Fatalf("SearchByKeyword: %v", err)
	}
	if len(results) != 2 || results[0].Content != "newer" {
		t.Fatalf("expected newer entry first, got %#v", results)
	}
}

// ExportSanitized 传入非法 scope 应返回错误。
func TestScopedStoreExportSanitizedInvalidScope(t *testing.T) {
	store := NewScopedStore("agent-1", "proj-1")
	if _, err := store.ExportSanitized("bogus"); !errors.Is(err, ErrInvalidScope) {
		t.Errorf("expected ErrInvalidScope, got %v", err)
	}
}

// normalizeRemote 的边界输入。
func TestNormalizeRemote(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"https://", ""},
		{"github.com", "github.com"},
		{"github.com/", "github.com"},
		{"git@github.com", "github.com"},
		{"git@github.com:", "github.com"},
		{"https://github.com", "github.com"},
		{"https://user@github.com/owner/repo", "github.com/owner/repo"},
		{"HTTPS://GitHub.COM/Owner/Repo.git", "github.com/Owner/Repo"},
	}
	for _, tc := range cases {
		if got := normalizeRemote(tc.in); got != tc.want {
			t.Errorf("normalizeRemote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// NormalizeProjectID 在仅有主机名的 remote 上也能得到稳定 ID。
func TestNormalizeProjectIDHostOnly(t *testing.T) {
	if got := NormalizeProjectID("github.com", "/tmp/whatever"); got != "github.com" {
		t.Errorf("NormalizeProjectID(host-only) = %q, want %q", got, "github.com")
	}
}
