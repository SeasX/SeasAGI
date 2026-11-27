package memory

import (
	"errors"
	"strings"
	"testing"
)

func TestScopedStoreDefaultIsolation(t *testing.T) {
	s := NewScopedStore("claude-code", "github.com/acme/repo")

	if err := s.StoreInScope(ScopeGlobal, &MemoryEntry{Content: "shared deployment rules", Category: "instruction", Relevance: 1}); err != nil {
		t.Fatalf("store global: %v", err)
	}
	if err := s.StoreInScope(ScopeProject, &MemoryEntry{Content: "shared project facts", Category: "fact", Relevance: 1}); err != nil {
		t.Fatalf("store project: %v", err)
	}
	if err := s.StoreInScope(ScopeAgent, &MemoryEntry{Content: "shared agent memory", Category: "fact", Relevance: 1}); err != nil {
		t.Fatalf("store agent: %v", err)
	}

	// Empty scope defaults to the current agent scope only.
	got, err := s.SearchByKeyword("", "shared", 0)
	if err != nil {
		t.Fatalf("search default: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("default search returned %d entries, want 1 (agent scope only)", len(got))
	}
	if got[0].Content != "shared agent memory" {
		t.Errorf("default search leaked other scope: %q", got[0].Content)
	}

	agent, err := s.SearchByKeyword(ScopeAgent, "shared", 0)
	if err != nil {
		t.Fatalf("search agent: %v", err)
	}
	if len(agent) != 1 || agent[0].Scope != ScopeAgent {
		t.Fatalf("agent scope returned %#v", agent)
	}

	// Retrieve must also stay inside the agent scope.
	retrieved, err := s.Retrieve("shared", 0)
	if err != nil {
		t.Fatalf("retrieve: %v", err)
	}
	if len(retrieved) != 1 || retrieved[0].Content != "shared agent memory" {
		t.Fatalf("retrieve leaked other scope: %#v", retrieved)
	}
}

func TestScopedStoreExplicitScope(t *testing.T) {
	s := NewScopedStore("claude-code", "github.com/acme/repo")
	s.StoreInScope(ScopeGlobal, &MemoryEntry{Content: "global note", Category: "fact"})
	s.StoreInScope(ScopeProject, &MemoryEntry{Content: "project note", Category: "fact"})
	s.StoreInScope(ScopeAgent, &MemoryEntry{Content: "agent note", Category: "fact"})

	proj, err := s.SearchByKeyword(ScopeProject, "note", 0)
	if err != nil {
		t.Fatalf("search project: %v", err)
	}
	if len(proj) != 1 || proj[0].Content != "project note" || proj[0].Owner != "github.com/acme/repo" {
		t.Fatalf("project scope returned %#v", proj)
	}

	global, err := s.SearchByKeyword(ScopeGlobal, "note", 0)
	if err != nil {
		t.Fatalf("search global: %v", err)
	}
	if len(global) != 1 || global[0].Content != "global note" {
		t.Fatalf("global scope returned %#v", global)
	}

	if _, err := s.SearchByKeyword("bogus", "note", 0); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope, got %v", err)
	}
}

func TestScopedStoreDelete(t *testing.T) {
	s := NewScopedStore("claude-code", "proj-1")
	s.StoreInScope(ScopeAgent, &MemoryEntry{Content: "first memory", Category: "fact"})
	s.StoreInScope(ScopeAgent, &MemoryEntry{Content: "second memory", Category: "fact"})

	entries, _ := s.SearchByKeyword(ScopeAgent, "", 0)
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}

	if err := s.Delete(entries[0].ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	remaining, _ := s.SearchByKeyword(ScopeAgent, "", 0)
	if len(remaining) != 1 {
		t.Fatalf("expected 1 entry after delete, got %d", len(remaining))
	}
	if remaining[0].ID == entries[0].ID {
		t.Error("deleted entry is still present")
	}

	if err := s.Delete("does-not-exist"); !errors.Is(err, ErrMemoryNotFound) {
		t.Fatalf("expected ErrMemoryNotFound, got %v", err)
	}
}

func TestScopedStoreClearScope(t *testing.T) {
	s := NewScopedStore("claude-code", "proj-1")
	s.StoreInScope(ScopeProject, &MemoryEntry{Content: "project one", Category: "fact"})
	s.StoreInScope(ScopeProject, &MemoryEntry{Content: "project two", Category: "fact"})
	s.StoreInScope(ScopeAgent, &MemoryEntry{Content: "agent one", Category: "fact"})

	if err := s.ClearScope(ScopeProject); err != nil {
		t.Fatalf("ClearScope: %v", err)
	}

	proj, _ := s.SearchByKeyword(ScopeProject, "", 0)
	if len(proj) != 0 {
		t.Fatalf("expected project scope to be empty, got %d", len(proj))
	}
	agent, _ := s.SearchByKeyword(ScopeAgent, "", 0)
	if len(agent) != 1 {
		t.Fatalf("expected agent scope to be untouched, got %d", len(agent))
	}

	if err := s.ClearScope("nope"); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope, got %v", err)
	}
}

func TestScopedStoreExportSanitized(t *testing.T) {
	s := NewScopedStore("claude-code", "proj-1")
	secret := "api_key=sk-live1234567890"
	email := "please contact admin@example.com about it"
	if err := s.StoreInScope(ScopeProject, &MemoryEntry{Content: secret + " and " + email, Category: "fact"}); err != nil {
		t.Fatalf("store: %v", err)
	}

	exported, err := s.ExportSanitized(ScopeProject)
	if err != nil {
		t.Fatalf("ExportSanitized: %v", err)
	}
	if len(exported) != 1 {
		t.Fatalf("expected 1 exported entry, got %d", len(exported))
	}
	content := exported[0].Content
	if strings.Contains(content, "sk-live1234567890") {
		t.Errorf("secret was not masked: %q", content)
	}
	if strings.Contains(content, "admin@example.com") {
		t.Errorf("email was not masked: %q", content)
	}
	if !strings.Contains(content, maskValue) {
		t.Errorf("expected masked marker in %q", content)
	}

	// The stored entry must remain intact (export works on copies).
	original, _ := s.SearchByKeyword(ScopeProject, "", 0)
	if !strings.Contains(original[0].Content, "sk-live1234567890") {
		t.Errorf("export mutated the stored entry: %q", original[0].Content)
	}
}

func TestNormalizeProjectID(t *testing.T) {
	want := "github.com/Org/Repo"

	cases := []struct {
		name   string
		remote string
	}{
		{"https", "https://github.com/Org/Repo.git"},
		{"https trailing slash", "https://github.com/Org/Repo/"},
		{"https with credentials", "https://user:pass@github.com/Org/Repo.git"},
		{"ssh scp-like", "git@github.com:Org/Repo.git"},
		{"ssh scheme", "ssh://git@github.com/Org/Repo.git"},
		{"git scheme", "git://github.com/Org/Repo.git"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeProjectID(tc.remote, "/tmp/whatever"); got != want {
				t.Errorf("NormalizeProjectID(%q) = %q, want %q", tc.remote, got, want)
			}
		})
	}

	// Missing remote falls back to a stable hash of the cleaned local path.
	local := NormalizeProjectID("", "/Users/dev/projects/my-app")
	if !strings.HasPrefix(local, "local:") {
		t.Fatalf("expected local: prefix, got %q", local)
	}
	if len(local) != len("local:")+16 {
		t.Errorf("expected 16 hex chars, got %q", local)
	}
	// Equivalent paths normalize to the same ID.
	if again := NormalizeProjectID("", "/Users/dev/projects/my-app/"); again != local {
		t.Errorf("path normalization not stable: %q vs %q", again, local)
	}
	if other := NormalizeProjectID("", "/Users/dev/projects/other-app"); other == local {
		t.Error("different paths produced the same project ID")
	}
}
