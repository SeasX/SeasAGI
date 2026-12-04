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

	// JobRetention 是已完成任务在本地保留的时长。
	JobRetention = 24 * time.Hour
	// jobStaleAfter 之后仍未完成的任务视为上次进程中断，重新入队。
	jobStaleAfter = 10 * time.Minute
	// MaxJobResultBytes 限制单个后台任务结果大小。
	MaxJobResultBytes = 1 << 20
)

// Job 是一个本地后台 Responses 任务。
type Job struct {
	ID        string          `json:"id"`
	Status    string          `json:"status"`
	Model     string          `json:"model"`
	Body      []byte          `json:"body"` // 0600 文件内的原始请求（base64 存储）
	Result    json.RawMessage `json:"result,omitempty"`
	Error     string          `json:"error,omitempty"`
	CreatedAt string          `json:"created_at"`
	UpdatedAt string          `json:"updated_at"`
	Attempts  int             `json:"attempts"`
}

type jobFile struct {
	Items []*Job `json:"items"`
}

// JobStore 是并发安全的后台任务存储。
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

// Create 入队一个后台任务。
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

// Get 返回任务副本。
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

// ClaimNext 取一个排队任务并标记为 running；没有任务时返回 false。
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

// Finish 把 running 任务推进到终态。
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
	job.Body = nil // 完成后不再保留原始请求
	s.persistLocked()
}

// Cancel 取消仍处于排队状态的任务。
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

// Purge 删除早于 before 的终态任务。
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
		// 上次进程在任务执行中退出：重新排队，保证应用重启后仍可完成。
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
