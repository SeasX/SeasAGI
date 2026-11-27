package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Memory scopes. "agent" is the default scope: retrieval only sees the current
// agent's own memories unless the caller explicitly asks for another scope.
const (
	ScopeGlobal  = "global"
	ScopeProject = "project"
	ScopeAgent   = "agent"
)

// Errors returned by the scoped store.
var (
	ErrInvalidScope   = errors.New("memory: invalid scope")
	ErrMemoryNotFound = errors.New("memory: entry not found")
)

// ScopedEntry is a memory entry together with its scope and owner. The owner is
// the agent ID for agent scope and the project ID for project scope.
type ScopedEntry struct {
	MemoryEntry
	Scope string `json:"scope"`
	Owner string `json:"owner,omitempty"`
}

// ScopedStore is a scope-aware in-memory store. It implements MemoryStore so it
// can be used anywhere the legacy store is expected; Store and Retrieve operate
// on the current agent's scope.
type ScopedStore struct {
	mu        sync.Mutex
	entries   map[string]*ScopedEntry
	counter   int
	agentID   string
	projectID string
}

// NewScopedStore creates a scoped store bound to a current agent and project.
// The project ID may be empty when no project is active.
func NewScopedStore(agentID, projectID string) *ScopedStore {
	return &ScopedStore{
		entries:   make(map[string]*ScopedEntry),
		agentID:   agentID,
		projectID: projectID,
	}
}

// StoreInScope stores an entry in the given scope. An empty scope defaults to
// the current agent scope.
func (s *ScopedStore) StoreInScope(scope string, entry *MemoryEntry) error {
	if entry == nil {
		return errors.New("memory: nil entry")
	}
	scope, err := normalizeScope(scope)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if entry.ID == "" {
		s.counter++
		entry.ID = "mem_" + time.Now().Format("20060102150405") + "_" + intToStr(s.counter)
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now()
	}

	owner := s.ownerFor(scope)
	cp := *entry
	s.entries[scopeKey(scope, owner, entry.ID)] = &ScopedEntry{
		MemoryEntry: cp,
		Scope:       scope,
		Owner:       owner,
	}
	return nil
}

// Store implements MemoryStore by storing into the current agent scope.
func (s *ScopedStore) Store(entry *MemoryEntry) error {
	return s.StoreInScope(ScopeAgent, entry)
}

// SearchByKeyword returns entries in the requested scope matching the keyword.
// An empty scope defaults to the current agent scope; project and global
// scopes are only returned when explicitly requested. An empty query returns
// every entry in the scope.
func (s *ScopedStore) SearchByKeyword(scope, query string, limit int) ([]ScopedEntry, error) {
	scope, err := normalizeScope(scope)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	owner := s.ownerFor(scope)
	q := strings.ToLower(strings.TrimSpace(query))

	var results []ScopedEntry
	for _, entry := range s.entries {
		if entry.Scope != scope || entry.Owner != owner {
			continue
		}
		if q != "" && !matchesKeyword(entry, q) {
			continue
		}
		results = append(results, *entry)
	}

	sortScoped(results)
	if limit > 0 && len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}

// Retrieve implements MemoryStore by searching only the current agent scope.
func (s *ScopedStore) Retrieve(query string, limit int) ([]MemoryEntry, error) {
	scoped, err := s.SearchByKeyword(ScopeAgent, query, limit)
	if err != nil {
		return nil, err
	}
	out := make([]MemoryEntry, 0, len(scoped))
	for _, e := range scoped {
		out = append(out, e.MemoryEntry)
	}
	return out, nil
}

// List returns every entry regardless of scope, newest first.
func (s *ScopedStore) List() ([]MemoryEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]MemoryEntry, 0, len(s.entries))
	for _, entry := range s.entries {
		out = append(out, entry.MemoryEntry)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

// Delete removes a single entry by ID across all scopes. It returns
// ErrMemoryNotFound when no such entry exists.
func (s *ScopedStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for key, entry := range s.entries {
		if entry.ID == id {
			delete(s.entries, key)
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrMemoryNotFound, id)
}

// ClearScope removes all entries in the requested scope. The scope must be
// given explicitly (project removes only the current project's entries).
func (s *ScopedStore) ClearScope(scope string) error {
	scope, err := normalizeScope(scope)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	owner := s.ownerFor(scope)
	for key, entry := range s.entries {
		if entry.Scope == scope && entry.Owner == owner {
			delete(s.entries, key)
		}
	}
	return nil
}

// Cleanup removes entries older than ttl across all scopes.
func (s *ScopedStore) Cleanup(ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	for key, entry := range s.entries {
		if now.Sub(entry.CreatedAt) > ttl {
			delete(s.entries, key)
		}
	}
	return nil
}

// ExportSanitized returns a copy of the entries in the requested scope with
// suspected sensitive values (API keys, tokens, passwords, emails) masked.
func (s *ScopedStore) ExportSanitized(scope string) ([]ScopedEntry, error) {
	entries, err := s.SearchByKeyword(scope, "", 0)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		entries[i].Content = sanitizeSensitive(entries[i].Content)
	}
	return entries, nil
}

func (s *ScopedStore) ownerFor(scope string) string {
	switch scope {
	case ScopeAgent:
		return s.agentID
	case ScopeProject:
		return s.projectID
	default:
		return ""
	}
}

func normalizeScope(scope string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "", ScopeAgent:
		return ScopeAgent, nil
	case ScopeProject:
		return ScopeProject, nil
	case ScopeGlobal:
		return ScopeGlobal, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidScope, scope)
	}
}

func scopeKey(scope, owner, id string) string {
	return scope + "|" + owner + "|" + id
}

func matchesKeyword(entry *ScopedEntry, lowerQuery string) bool {
	if strings.Contains(strings.ToLower(entry.Content), lowerQuery) {
		return true
	}
	return strings.Contains(strings.ToLower(entry.Category), lowerQuery)
}

func sortScoped(entries []ScopedEntry) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Relevance != entries[j].Relevance {
			return entries[i].Relevance > entries[j].Relevance
		}
		return entries[i].CreatedAt.After(entries[j].CreatedAt)
	})
}

var (
	sensitiveAssignmentRE = regexp.MustCompile(`(?i)((?:"?)(?:api[_-]?key|access[_-]?token|auth[_-]?token|token|password|secret|authorization)(?:"?)\s*[:=]\s*)(?:"?)([^\s",;]+)`)
	sensitiveKeyRE        = regexp.MustCompile(`\b(sk|pk|ghp|gho|xox[baprs])-[A-Za-z0-9_\-]{6,}`)
	sensitiveEmailRE      = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
)

const maskValue = "[REDACTED]"

func sanitizeSensitive(text string) string {
	text = sensitiveAssignmentRE.ReplaceAllString(text, "$1"+maskValue)
	text = sensitiveKeyRE.ReplaceAllString(text, maskValue)
	text = sensitiveEmailRE.ReplaceAllString(text, maskValue)
	return text
}

// NormalizeProjectID derives a stable project identifier. It prefers a
// normalized form of the git remote (host + owner + repo) and falls back to a
// hash of the cleaned local path when no remote is available.
func NormalizeProjectID(gitRemote, localPath string) string {
	if id := normalizeRemote(gitRemote); id != "" {
		return id
	}
	cleaned := filepath.ToSlash(filepath.Clean(strings.TrimSpace(localPath)))
	sum := sha256.Sum256([]byte(cleaned))
	return "local:" + hex.EncodeToString(sum[:])[:16]
}

var remoteSchemeRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.\-]*://`)

func normalizeRemote(remote string) string {
	r := strings.TrimSpace(remote)
	if r == "" {
		return ""
	}

	// git@host:owner/repo (scp-like syntax).
	if strings.HasPrefix(r, "git@") {
		r = strings.TrimPrefix(r, "git@")
		r = strings.Replace(r, ":", "/", 1)
	} else {
		r = remoteSchemeRE.ReplaceAllString(r, "")
		// Drop any "user[:pass]@" userinfo.
		if at := strings.Index(r, "@"); at >= 0 {
			r = r[at+1:]
		}
	}

	r = strings.TrimRight(r, "/")
	r = strings.TrimSuffix(r, ".git")
	r = strings.TrimRight(r, "/")
	if r == "" {
		return ""
	}

	// Lowercase only the host segment for stability across case variants.
	parts := strings.SplitN(r, "/", 2)
	host := strings.ToLower(parts[0])
	if len(parts) == 1 {
		return host
	}
	return host + "/" + parts[1]
}
