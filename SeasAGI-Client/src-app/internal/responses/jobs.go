package responses

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	JobQueued    = "queued"
	JobRunning   = "running"
	JobSucceeded = "succeeded"
	JobFailed    = "failed"
	JobCancelled = "cancelled"

	// JobRetention is how long completed jobs are retained locally.
	JobRetention = 24 * time.Hour
	// Jobs still unfinished after jobStaleAfter are treated as interrupted by a previous process and re-queued.
	jobStaleAfter = 10 * time.Minute
	// MaxJobResultBytes limits the size of a single background job result.
	MaxJobResultBytes = 1 << 20
)

// Job is a local background Responses job.
type Job struct {
	ID        string          `json:"id"`
	Status    string          `json:"status"`
	Model     string          `json:"model"`
	Body      []byte          `json:"body"` // the raw request inside a 0600 file (stored as base64)
	Result    json.RawMessage `json:"result,omitempty"`
	Error     string          `json:"error,omitempty"`
	CreatedAt string          `json:"created_at"`
	UpdatedAt string          `json:"updated_at"`
	Attempts  int             `json:"attempts"`
}

type jobFile struct {
	Items []*Job `json:"items"`
}

// JobStore is a concurrency-safe background job store.
type JobStore struct {
	mu    sync.Mutex
	path  string
	items map[string]*Job
}

func NewJobStore(path string) *JobStore {
	store := &JobStore{path: path, items: make(map[string]*Job)}
	store.load()
	return store
}

// Create enqueues a background job.
func (s *JobStore) Create(model string, body []byte) *Job {
	job := &Job{
		ID:        newJobID(),
		Status:    JobQueued,
		Model:     model,
		Body:      append([]byte(nil), body...),
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	job.UpdatedAt = job.CreatedAt
	if s == nil {
		return job
	}
	s.mu.Lock()
	s.items[job.ID] = job
	s.persistLocked()
	s.mu.Unlock()
	return job
}

// Get returns a copy of the job.
func (s *JobStore) Get(id string) (Job, bool) {
	if s == nil {
		return Job{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.items[id]
	if !ok {
		return Job{}, false
	}
	return *job, true
}

// ClaimNext takes a queued job and marks it running; returns false when there is no job.
func (s *JobStore) ClaimNext() (Job, bool) {
	if s == nil {
		return Job{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	s.requeueStaleLocked(now)
	var picked *Job
	for _, job := range s.items {
		if job.Status != JobQueued {
			continue
		}
		if picked == nil || job.CreatedAt < picked.CreatedAt {
			picked = job
		}
	}
	if picked == nil {
		return Job{}, false
	}
	picked.Status = JobRunning
	picked.Attempts++
	picked.UpdatedAt = now.Format(time.RFC3339)
	s.persistLocked()
	return *picked, true
}

// Finish advances a running job to a terminal state.
func (s *JobStore) Finish(id, status string, result []byte, errMsg string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.items[id]
	if !ok || job.Status != JobRunning {
		return
	}
	job.Status = status
	job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if status == JobSucceeded && len(result) > 0 && len(result) <= MaxJobResultBytes {
		job.Result = json.RawMessage(append([]byte(nil), result...))
	}
	if errMsg != "" {
		job.Error = truncate(errMsg, 2000)
	}
	job.Body = nil // no longer retain the raw request after completion
	s.persistLocked()
}

// Cancel cancels a job that is still queued.
func (s *JobStore) Cancel(id string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.items[id]
	if !ok || job.Status != JobQueued {
		return false
	}
	job.Status = JobCancelled
	job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	job.Body = nil
	s.persistLocked()
	return true
}

// Purge deletes terminal jobs older than before.
func (s *JobStore) Purge(before time.Time) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for id, job := range s.items {
		if job.Status == JobQueued || job.Status == JobRunning {
			continue
		}
		updated, err := time.Parse(time.RFC3339, job.UpdatedAt)
		if err == nil && updated.Before(before) {
			delete(s.items, id)
			changed = true
		}
	}
	if changed {
		s.persistLocked()
	}
}

func (s *JobStore) requeueStaleLocked(now time.Time) {
	changed := false
	for _, job := range s.items {
		if job.Status != JobRunning {
			continue
		}
		updated, err := time.Parse(time.RFC3339, job.UpdatedAt)
		if err == nil && now.Sub(updated) > jobStaleAfter {
			job.Status = JobQueued
			job.UpdatedAt = now.Format(time.RFC3339)
			changed = true
		}
	}
	if changed {
		s.persistLocked()
	}
}

func (s *JobStore) load() {
	if s.path == "" {
		return
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var file jobFile
	if err := json.Unmarshal(data, &file); err != nil {
		return
	}
	now := time.Now().UTC()
	for _, job := range file.Items {
		if job == nil || job.ID == "" {
			continue
		}
		// The previous process exited during task execution: requeue it so it can complete after an app restart.
		if job.Status == JobRunning {
			job.Status = JobQueued
			job.UpdatedAt = now.Format(time.RFC3339)
		}
		s.items[job.ID] = job
	}
}

func (s *JobStore) persistLocked() {
	if s.path == "" {
		return
	}
	file := jobFile{Items: make([]*Job, 0, len(s.items))}
	for _, job := range s.items {
		file.Items = append(file.Items, job)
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

func newJobID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "resp_bg_" + time.Now().UTC().Format("20060102150405")
	}
	return "resp_bg_" + hex.EncodeToString(buf)
}

func truncate(value string, limit int) string {
	if limit <= 0 || len(value) <= limit {
		return value
	}
	return value[:limit]
}
