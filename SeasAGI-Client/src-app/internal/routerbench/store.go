package routerbench

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// maxStoredRuns caps the history file so repeated benchmarks cannot grow without bound.
const maxStoredRuns = 50

type storeFile struct {
	Runs []Run `json:"runs"`
}

// Store persists the newest benchmark rows as JSON under the app data directory.
type Store struct {
	Path string
	mu   sync.Mutex
}

// DefaultPath returns ~/Library/Application Support/SeasAGI/routerbench.json (or a relative fallback).
func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "routerbench.json"
	}
	return filepath.Join(home, "Library", "Application Support", "SeasAGI", "routerbench.json")
}

func (s *Store) Load() []Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.Path)
	if err != nil {
		return nil
	}
	var f storeFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil
	}
	sort.SliceStable(f.Runs, func(i, j int) bool { return f.Runs[i].CreatedAt > f.Runs[j].CreatedAt })
	return f.Runs
}

// Append stores runs (newest first) and trims to maxStoredRuns.
func (s *Store) Append(runs []Run) error {
	if len(runs) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	existing := []Run{}
	if data, err := os.ReadFile(s.Path); err == nil {
		var f storeFile
		if json.Unmarshal(data, &f) == nil {
			existing = f.Runs
		}
	}
	merged := append(append([]Run{}, runs...), existing...)
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].CreatedAt > merged[j].CreatedAt })
	if len(merged) > maxStoredRuns {
		merged = merged[:maxStoredRuns]
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(storeFile{Runs: merged}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}
