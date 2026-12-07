package memory

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// errStore is a MemoryStore whose every operation fails, used to cover the error branches in the in-memory implementation
// that are never triggered otherwise.
type errStore struct{ err error }

func (e *errStore) Store(*MemoryEntry) error                    { return e.err }
func (e *errStore) Retrieve(string, int) ([]MemoryEntry, error) { return nil, e.err }
func (e *errStore) List() ([]MemoryEntry, error)                { return nil, e.err }
func (e *errStore) Delete(string) error                         { return e.err }
func (e *errStore) Cleanup(time.Duration) error                 { return e.err }

// captureStore records the TTL received by Cleanup, used to assert Manager.Cleanup's conversion.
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

// After a preference is extracted, a write failure should be returned upward.
func TestManagerExtractStoreErrorPreference(t *testing.T) {
	mgr := NewManager(&errStore{err: errors.New("store failed")}, MemoryConfig{Enabled: true})
	messages := []map[string]any{
		{"role": "user", "content": "I prefer Go"},
	}
	if err := mgr.ExtractAndStore(messages, "session-1"); err == nil {
		t.Error("expected store error to propagate from preference")
	}
}

// After an instruction is extracted, a write failure should be returned upward.
func TestManagerExtractStoreErrorInstruction(t *testing.T) {
	mgr := NewManager(&errStore{err: errors.New("store failed")}, MemoryConfig{Enabled: true})
	messages := []map[string]any{
		{"role": "user", "content": "Always reply in English"},
	}
	if err := mgr.ExtractAndStore(messages, "session-1"); err == nil {
		t.Error("expected store error to propagate from instruction")
	}
}

// After a fact is extracted, a write failure should be returned upward.
func TestManagerExtractStoreErrorFact(t *testing.T) {
	mgr := NewManager(&errStore{err: errors.New("store failed")}, MemoryConfig{Enabled: true})
	long := strings.Repeat("This is a sentence. ", 10) // >100 characters and contains "is"
	messages := []map[string]any{
		{"role": "assistant", "content": long},
	}
	if err := mgr.ExtractAndStore(messages, "session-1"); err == nil {
		t.Error("expected store error to propagate from fact")
	}
}

// A session from which nothing can be extracted should not produce any memory.
func TestManagerExtractSkipsIrrelevantMessages(t *testing.T) {
	mgr := NewManager(NewInMemoryStore(), MemoryConfig{Enabled: true})
	messages := []map[string]any{
		{"role": "user", "content": ""},              // empty content, skipped
		{"role": "user", "content": "just chatting"}, // no extractable pattern
		{"role": "system", "content": "system note"}, // not user/assistant
		{"role": "assistant", "content": 12345},      // non-string content, treated as empty
		{"role": "tool", "content": "tool output"},   // not user/assistant
	}
	if err := mgr.ExtractAndStore(messages, "session-1"); err != nil {
		t.Fatalf("ExtractAndStore: %v", err)
	}
	entries, _ := mgr.ListMemories()
	if len(entries) != 0 {
		t.Errorf("expected 0 entries, got %d", len(entries))
	}
}

// RetrieveAndInject should return the messages as-is when the underlying retrieval errors.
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

// RetrieveAndInject should return the messages as-is when disabled.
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

// When a system message already exists and its content is not a string, no system message should be added.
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

// AddMemory should not write to the store when disabled.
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

// Cleanup should convert TTLHours to time.Duration and pass it to the store.
func TestManagerCleanup(t *testing.T) {
	store := &captureStore{}
	mgr := NewManager(store, MemoryConfig{Enabled: true, TTLHours: 3})

	mgr.Cleanup()

	if store.ttl != 3*time.Hour {
		t.Errorf("expected ttl 3h, got %v", store.ttl)
	}
}

// The various branches of extractFact.
func TestExtractFact(t *testing.T) {
	if e := extractFact("too short"); e != nil {
		t.Errorf("short content should not be a fact, got %#v", e)
	}

	longNoVerb := strings.Repeat("x", 150)
	if e := extractFact(longNoVerb); e != nil {
		t.Errorf("long content without a be-verb should not be a fact, got %#v", e)
	}

	longish := "This is " + strings.Repeat("y", 150) // >100 and <200
	e := extractFact(longish)
	if e == nil || e.Category != "fact" || e.Content != longish {
		t.Errorf("expected fact for %d-char content, got %#v", len(longish), e)
	}

	long := "It is " + strings.Repeat("z", 300) // >200, should be truncated
	e2 := extractFact(long)
	if e2 == nil {
		t.Fatal("expected fact for long content")
	}
	if len(e2.Content) != 203 || !strings.HasSuffix(e2.Content, "...") {
		t.Errorf("expected truncated 203-char fact, got len=%d", len(e2.Content))
	}
}

// --- InMemoryStore ---

// It should also hit when query contains content (reverse matching of Contains).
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

// limit should truncate the results and sort by relevance descending.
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

// Cleanup should remove expired entries and keep unexpired ones.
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

// intToStr covers both the 0 and non-0 branches.
func TestIntToStr(t *testing.T) {
	cases := map[int]string{0: "0", 1: "1", 123: "123", 1000000: "1000000"}
	for n, want := range cases {
		if got := intToStr(n); got != want {
			t.Errorf("intToStr(%d) = %q, want %q", n, got, want)
		}
	}
}

// --- ScopedStore ---

// Store writes to the current agent scope by default; List returns all entries.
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

// Cleanup removes expired entries.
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

// StoreInScope should return an error when passed a nil entry.
func TestScopedStoreStoreNilEntry(t *testing.T) {
	store := NewScopedStore("agent-1", "proj-1")
	if err := store.StoreInScope(ScopeAgent, nil); err == nil {
		t.Error("expected error for nil entry")
	}
}

// StoreInScope should return an error when passed an invalid scope.
func TestScopedStoreStoreInvalidScope(t *testing.T) {
	store := NewScopedStore("agent-1", "proj-1")
	if err := store.StoreInScope("bogus", &MemoryEntry{Content: "x"}); !errors.Is(err, ErrInvalidScope) {
		t.Errorf("expected ErrInvalidScope, got %v", err)
	}
}

// SearchByKeyword's limit truncation, category matching, and sorting.
func TestScopedStoreSearchLimitCategorySort(t *testing.T) {
	store := NewScopedStore("agent-1", "proj-1")
	store.StoreInScope(ScopeAgent, &MemoryEntry{Content: "alpha", Category: "preference", Relevance: 0.5})
	store.StoreInScope(ScopeAgent, &MemoryEntry{Content: "beta", Category: "fact", Relevance: 0.9})
	store.StoreInScope(ScopeAgent, &MemoryEntry{Content: "gamma", Category: "fact", Relevance: 0.7})

	// category hit (content does not contain "fact").
	byCategory, err := store.SearchByKeyword(ScopeAgent, "fact", 0)
	if err != nil {
		t.Fatalf("SearchByKeyword: %v", err)
	}
	if len(byCategory) != 2 {
		t.Fatalf("expected 2 category matches, got %d", len(byCategory))
	}

	// limit truncation + relevance descending.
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

// sortScoped sorts by CreatedAt descending when relevance is equal.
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

// ExportSanitized should return an error when passed an invalid scope.
func TestScopedStoreExportSanitizedInvalidScope(t *testing.T) {
	store := NewScopedStore("agent-1", "proj-1")
	if _, err := store.ExportSanitized("bogus"); !errors.Is(err, ErrInvalidScope) {
		t.Errorf("expected ErrInvalidScope, got %v", err)
	}
}

// Boundary inputs of normalizeRemote.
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

// NormalizeProjectID can also produce a stable ID for a remote with only a hostname.
func TestNormalizeProjectIDHostOnly(t *testing.T) {
	if got := NormalizeProjectID("github.com", "/tmp/whatever"); got != "github.com" {
		t.Errorf("NormalizeProjectID(host-only) = %q, want %q", got, "github.com")
	}
}
