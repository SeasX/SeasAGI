package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Store is the Eval persistence store.
type Store struct {
	mu      sync.RWMutex
	dataDir string
}

// NewStore creates a store.
func NewStore(dataDir string) *Store {
	return &Store{dataDir: dataDir}
}

// ensureDir ensures the directory exists.
func (s *Store) ensureDir() error {
	return os.MkdirAll(s.dataDir, 0755)
}

// validID validates suiteID/runID: the ID comes from the frontend, and when it contains a path separator, filepath.Join would write outside the data directory.
func validID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, `/\`)
}

// suitePath returns the suite file path.
func (s *Store) suitePath(suiteID string) string {
	return filepath.Join(s.dataDir, fmt.Sprintf("suite-%s.json", suiteID))
}

// runPath returns the run file path.
func (s *Store) runPath(runID string) string {
	return filepath.Join(s.dataDir, fmt.Sprintf("run-%s.json", runID))
}

// SaveSuite saves a test suite.
func (s *Store) SaveSuite(suite *EvalSuite) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if suite == nil || !validID(suite.ID) {
		return fmt.Errorf("非法 suite ID")
	}
	if err := s.ensureDir(); err != nil {
		return fmt.Errorf("创建目录失败: %w", err)
	}

	data, err := json.MarshalIndent(suite, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 suite 失败: %w", err)
	}

	return os.WriteFile(s.suitePath(suite.ID), data, 0644)
}

// LoadSuite loads a test suite.
func (s *Store) LoadSuite(suiteID string) (*EvalSuite, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if !validID(suiteID) {
		return nil, fmt.Errorf("非法 suite ID: %q", suiteID)
	}
	data, err := os.ReadFile(s.suitePath(suiteID))
	if err != nil {
		return nil, err
	}

	var suite EvalSuite
	if err := json.Unmarshal(data, &suite); err != nil {
		return nil, err
	}
	return &suite, nil
}

// ListSuites lists all suites.
func (s *Store) ListSuites() ([]*EvalSuite, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(s.dataDir)
	if err != nil {
		return nil, err
	}

	var suites []*EvalSuite
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !filepath.IsAbs(name) && !matchSuiteFile(name) {
			continue
		}

		data, err := os.ReadFile(filepath.Join(s.dataDir, name))
		if err != nil {
			continue
		}

		var suite EvalSuite
		if err := json.Unmarshal(data, &suite); err != nil {
			continue
		}
		suites = append(suites, &suite)
	}

	// Sort by CreatedAt descending
	sort.Slice(suites, func(i, j int) bool {
		return suites[i].CreatedAt > suites[j].CreatedAt
	})

	return suites, nil
}

// matchSuiteFile checks whether a file name matches the suite file pattern.
func matchSuiteFile(name string) bool {
	return len(name) > 6 && name[:6] == "suite-" && filepath.Ext(name) == ".json"
}

// matchRunFile checks whether a file name matches the run file pattern.
func matchRunFile(name string) bool {
	return len(name) > 4 && name[:4] == "run-" && filepath.Ext(name) == ".json"
}

// SaveRun saves a run record.
func (s *Store) SaveRun(run *PersistedEvalRun) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if run == nil || !validID(run.ID) {
		return fmt.Errorf("非法 run ID")
	}
	if err := s.ensureDir(); err != nil {
		return fmt.Errorf("创建目录失败: %w", err)
	}

	data, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 run 失败: %w", err)
	}

	return os.WriteFile(s.runPath(run.ID), data, 0644)
}

// LoadRun loads a run record.
func (s *Store) LoadRun(runID string) (*PersistedEvalRun, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if !validID(runID) {
		return nil, fmt.Errorf("非法 run ID: %q", runID)
	}
	data, err := os.ReadFile(s.runPath(runID))
	if err != nil {
		return nil, err
	}

	var run PersistedEvalRun
	if err := json.Unmarshal(data, &run); err != nil {
		return nil, err
	}
	return &run, nil
}

// ListRuns lists all run records (sorted by time descending).
func (s *Store) ListRuns() ([]*PersistedEvalRun, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(s.dataDir)
	if err != nil {
		return nil, err
	}

	var runs []*PersistedEvalRun
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !matchRunFile(name) {
			continue
		}

		data, err := os.ReadFile(filepath.Join(s.dataDir, name))
		if err != nil {
			continue
		}

		var run PersistedEvalRun
		if err := json.Unmarshal(data, &run); err != nil {
			continue
		}
		runs = append(runs, &run)
	}

	// Sort by CreatedAt descending
	sort.Slice(runs, func(i, j int) bool {
		return runs[i].CreatedAt > runs[j].CreatedAt
	})

	return runs, nil
}

// ListRunsByTarget lists run records by target type + reference.
func (s *Store) ListRunsByTarget(targetType TargetType, targetRef string) ([]*PersistedEvalRun, error) {
	allRuns, err := s.ListRuns()
	if err != nil {
		return nil, err
	}

	var filtered []*PersistedEvalRun
	for _, run := range allRuns {
		if run.TargetType == targetType && run.TargetRef == targetRef {
			filtered = append(filtered, run)
		}
	}

	return filtered, nil
}

// ListRunsBySuite lists run records by suite ID.
func (s *Store) ListRunsBySuite(suiteID string) ([]*PersistedEvalRun, error) {
	allRuns, err := s.ListRuns()
	if err != nil {
		return nil, err
	}

	var filtered []*PersistedEvalRun
	for _, run := range allRuns {
		if run.SuiteID == suiteID {
			filtered = append(filtered, run)
		}
	}

	return filtered, nil
}

// GetLatestRunForTarget gets the latest run record for the given target (for
// routing decisions).
func (s *Store) GetLatestRunForTarget(targetType TargetType, targetRef string) (*PersistedEvalRun, error) {
	runs, err := s.ListRunsByTarget(targetType, targetRef)
	if err != nil {
		return nil, err
	}
	if len(runs) == 0 {
		return nil, nil
	}
	return runs[0], nil // ListRunsByTarget is already sorted by time descending
}

// DeleteSuite deletes a test suite.
func (s *Store) DeleteSuite(suiteID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validID(suiteID) {
		return fmt.Errorf("非法 suite ID: %q", suiteID)
	}
	return os.Remove(s.suitePath(suiteID))
}

// DeleteRun deletes a run record.
func (s *Store) DeleteRun(runID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validID(runID) {
		return fmt.Errorf("非法 run ID: %q", runID)
	}
	return os.Remove(s.runPath(runID))
}
