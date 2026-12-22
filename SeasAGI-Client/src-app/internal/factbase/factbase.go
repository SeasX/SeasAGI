// Package factbase is the narrow session-sedimentation store: a
// project-level fact base distilled from coding-agent sessions.
//
// Narrow by design (this is the gated first step, not a general memory
// layer):
//   - Only coding-agent sessions, grouped by project.
//   - Only high-precision extractors: explicit user notes ("记住 …",
//     "remember …"), code file paths, backticked commands, and a fixed
//     dictionary of technology names. Ordinary prose sediments nothing.
//   - Every fact carries evidence (how many messages, how many distinct
//     sessions) and first/last seen times. Low-evidence ambient facts
//     (paths/commands/tech) are hidden until they repeat.
//   - Everything passes through logging.RedactText before it is stored:
//     sedimentation must never become a second copy of a secret. The
//     redaction precondition ships with the log pipeline; this package
//     consumes it, it does not re-implement it.
package factbase

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/sessions"
)

// Kind classifies a fact.
type Kind string

const (
	KindNote    Kind = "note"    // explicitly stated by the user
	KindPath    Kind = "path"    // code file path referenced repeatedly
	KindCommand Kind = "command" // backticked shell command
	KindTech    Kind = "tech"    // technology from the fixed dictionary
)

// Fact is one sedimented project fact with its evidence.
type Fact struct {
	Project   string    `json:"project"`
	Kind      Kind      `json:"kind"`
	Text      string    `json:"text"`
	Evidence  int       `json:"evidence"` // messages supporting this fact
	Sessions  int       `json:"sessions"` // distinct sessions supporting it
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`

	sessionIDs map[string]bool // internal dedupe set, not persisted as-is
}

// noteMarkers introduce an explicit user note. The clause after the
// marker is the fact.
var noteMarkers = []string{"记住：", "记住:", "记住", "remember:", "remember that", "note that", "注意："}

var pathRe = regexp.MustCompile(`(?:[A-Za-z0-9_\-.]+/)+[A-Za-z0-9_\-.]+\.(?:go|ts|tsx|js|jsx|py|rs|java|md|yaml|yml|json|toml|sql|sh)\b`)

var commandHeads = map[string]bool{
	"go": true, "npm": true, "npx": true, "git": true, "docker": true,
	"kubectl": true, "python": true, "python3": true, "cargo": true,
	"make": true, "curl": true, "wails": true,
}

var backtickRe = regexp.MustCompile("`([^`\n]{2,80})`")

// techDictionary is deliberately small and fixed: sedimentation quality
// comes from precision, not coverage.
var techDictionary = []string{
	"react", "typescript", "golang", "python", "rust", "postgres", "postgresql",
	"mysql", "sqlite", "redis", "docker", "kubernetes", "gin", "wails",
	"tailwind", "vite", "next.js", "vue", "kafka", "graphql", "mongodb",
	"elasticsearch", "nginx", "terraform", "swift", "kotlin",
}

// Extract distils facts from one session's messages for one project.
// sessionID attributes evidence; now stamps first/last seen for facts
// whose messages carry no timestamp.
func Extract(project, sessionID string, msgs []sessions.Message) []Fact {
	byKey := make(map[string]*Fact)
	add := func(kind Kind, text string, at time.Time) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		text = logging.RedactText(text)
		key := string(kind) + "\x00" + strings.ToLower(text)
		f := byKey[key]
		if f == nil {
			f = &Fact{Project: project, Kind: kind, Text: text, FirstSeen: at, LastSeen: at, sessionIDs: map[string]bool{}}
			byKey[key] = f
		}
		f.Evidence++
		if sessionID != "" {
			f.sessionIDs[sessionID] = true
		}
		if at.Before(f.FirstSeen) {
			f.FirstSeen = at
		}
		if at.After(f.LastSeen) {
			f.LastSeen = at
		}
	}

	for _, m := range msgs {
		at := m.Timestamp
		content := m.Content
		if m.Role == "user" {
			lower := strings.ToLower(content)
			for _, marker := range noteMarkers {
				idx := strings.Index(lower, strings.ToLower(marker))
				if idx < 0 {
					continue
				}
				note := strings.TrimSpace(content[idx+len(marker):])
				if nl := strings.IndexByte(note, '\n'); nl >= 0 {
					note = strings.TrimSpace(note[:nl])
				}
				if len(note) > 200 {
					note = note[:200]
				}
				if len(note) >= 4 {
					add(KindNote, note, at)
				}
				break
			}
		}
		for _, p := range pathRe.FindAllString(content, -1) {
			add(KindPath, p, at)
		}
		for _, span := range backtickRe.FindAllStringSubmatch(content, -1) {
			fields := strings.Fields(span[1])
			if len(fields) >= 2 && commandHeads[fields[0]] {
				add(KindCommand, fields[0]+" "+fields[1], at)
			}
		}
		lowerContent := strings.ToLower(content)
		for _, tech := range techDictionary {
			if strings.Contains(lowerContent, tech) {
				add(KindTech, tech, at)
			}
		}
	}

	out := make([]Fact, 0, len(byKey))
	for _, f := range byKey {
		f.Sessions = len(f.sessionIDs)
		out = append(out, *f)
	}
	return out
}

// Store persists facts as one JSON file and merges new evidence in.
type Store struct {
	mu    sync.Mutex
	path  string
	facts map[string]*Fact // key: project \x00 kind \x00 lower(text)
}

// NewStore creates a Store backed by the given file path.
func NewStore(path string) *Store {
	return &Store{path: path, facts: make(map[string]*Fact)}
}

func factKey(project string, kind Kind, text string) string {
	return project + "\x00" + string(kind) + "\x00" + strings.ToLower(text)
}

// Load reads the persisted facts (a missing file is an empty base).
func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var stored []Fact
	if err := json.Unmarshal(data, &stored); err != nil {
		return err
	}
	for _, f := range stored {
		cp := f
		cp.sessionIDs = map[string]bool{}
		s.facts[factKey(f.Project, f.Kind, f.Text)] = &cp
	}
	return nil
}

// Save persists the current facts atomically (temp file + rename, 0600).
func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	all := make([]Fact, 0, len(s.facts))
	for _, f := range s.facts {
		all = append(all, *f)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Project != all[j].Project {
			return all[i].Project < all[j].Project
		}
		return all[i].Text < all[j].Text
	})
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(s.path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Merge folds extracted facts into the store: same project+kind+text
// accumulates evidence instead of duplicating.
func (s *Store) Merge(incoming []Fact) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range incoming {
		key := factKey(f.Project, f.Kind, f.Text)
		if cur, ok := s.facts[key]; ok {
			cur.Evidence += f.Evidence
			cur.Sessions += f.Sessions
			if f.FirstSeen.Before(cur.FirstSeen) {
				cur.FirstSeen = f.FirstSeen
			}
			if f.LastSeen.After(cur.LastSeen) {
				cur.LastSeen = f.LastSeen
			}
			continue
		}
		cp := f
		cp.sessionIDs = map[string]bool{}
		s.facts[key] = &cp
	}
}

// List returns a project's visible facts: notes always show; ambient
// facts (path/command/tech) need at least 2 supporting messages so a
// single passing mention does not sediment. Sorted by evidence.
func (s *Store) List(project string) []Fact {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Fact, 0)
	for _, f := range s.facts {
		if f.Project != project {
			continue
		}
		if f.Kind != KindNote && f.Evidence < 2 {
			continue
		}
		out = append(out, *f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Evidence != out[j].Evidence {
			return out[i].Evidence > out[j].Evidence
		}
		return out[i].Text < out[j].Text
	})
	return out
}

// Projects lists every project that has any stored fact.
func (s *Store) Projects() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	for _, f := range s.facts {
		seen[f.Project] = true
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
