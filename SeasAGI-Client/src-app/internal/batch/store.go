package batch

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Store is the batch persistent store (filesystem implementation).
//
// experimental: not wired into the production path; before reuse, add the cross-process write locking,
// expiration cleanup, and disk quotas listed in the package comment, otherwise concurrent writes from multiple instances overwrite each other.
type Store struct {
	mu      sync.RWMutex
	dataDir string
	// onSave is called after a checkpoint is successfully written to disk; only used by tests to count writes; nil in production.
	onSave func()
}

// NewStore creates a store (experimental, not wired into the production path).
func NewStore(dataDir string) *Store {
	return &Store{dataDir: dataDir}
}

func (s *Store) ensureDir() error {
	if err := os.MkdirAll(s.dataDir, 0o700); err != nil {
		return err
	}
	// The existing dir may have been created with 0755 by an older version, so tighten permissions explicitly.
	return os.Chmod(s.dataDir, 0o700)
}

func (s *Store) batchPath(id string) string {
	return filepath.Join(s.dataDir, fmt.Sprintf("batch-%s.json", id))
}

func (s *Store) checkpointPath(batchID string) string {
	return filepath.Join(s.dataDir, fmt.Sprintf("checkpoints-%s.json", batchID))
}

// CreateBatch creates a batch record.
func (s *Store) CreateBatch(endpoint, completionWindow, inputFileID, apiKeyID, model string, metadata map[string]interface{}) (*BatchRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureDir(); err != nil {
		return nil, fmt.Errorf("创建目录失败: %w", err)
	}

	id := generateBatchID()
	record := &BatchRecord{
		ID:               id,
		Endpoint:         endpoint,
		CompletionWindow: completionWindow,
		Status:           StatusValidating,
		InputFileID:      inputFileID,
		APIKeyID:         apiKeyID,
		Model:            model,
		Metadata:         metadata,
		CreatedAt:        nowUnix(),
	}

	if err := s.saveBatch(record); err != nil {
		return nil, err
	}

	return record, nil
}

// saveBatch saves the record to a file.
func (s *Store) saveBatch(record *BatchRecord) error {
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化失败: %w", err)
	}
	return os.WriteFile(s.batchPath(record.ID), data, 0o600)
}

// GetBatch gets a record.
func (s *Store) GetBatch(id string) (*BatchRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	data, err := os.ReadFile(s.batchPath(id))
	if err != nil {
		return nil, err
	}
	// Tighten existing file permissions on read (older versions may have written with 0644).
	_ = os.Chmod(s.batchPath(id), 0o600)

	var record BatchRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, err
	}
	return &record, nil
}

// UpdateBatchStatus updates the status (validating state machine legality).
func (s *Store) UpdateBatchStatus(id string, newStatus BatchStatus) (*BatchRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.getBatchUnlocked(id)
	if err != nil {
		return nil, err
	}

	if !IsValidTransition(record.Status, newStatus) {
		return nil, fmt.Errorf("非法状态转换: %s → %s", record.Status, newStatus)
	}

	record.Status = newStatus
	ts := nowUnix()
	switch newStatus {
	case StatusInProgress:
		record.InProgressAt = ts
	case StatusFinalizing:
		record.FinalizingAt = ts
	case StatusCompleted:
		record.CompletedAt = ts
	case StatusFailed:
		record.FailedAt = ts
	case StatusExpired:
		record.ExpiredAt = ts
	case StatusCancelling:
		record.CancellingAt = ts
	case StatusCancelled:
		record.CancelledAt = ts
	}

	if err := s.saveBatch(record); err != nil {
		return nil, err
	}
	return record, nil
}

// getBatchUnlocked reads a record (without locking).
func (s *Store) getBatchUnlocked(id string) (*BatchRecord, error) {
	data, err := os.ReadFile(s.batchPath(id))
	if err != nil {
		return nil, err
	}
	// Tighten existing file permissions on read (older versions may have written with 0644).
	_ = os.Chmod(s.batchPath(id), 0o600)
	var record BatchRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, err
	}
	return &record, nil
}

// UpdateRequestCounts updates the request counts.
func (s *Store) UpdateRequestCounts(id string, total, completed, failed int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, err := s.getBatchUnlocked(id)
	if err != nil {
		return err
	}

	record.RequestCountsTotal = total
	record.RequestCountsCompleted = completed
	record.RequestCountsFailed = failed

	return s.saveBatch(record)
}

// ListBatches queries with cursor pagination.
// Sorted by created_at DESC + id DESC; after is the ID of the last item on the previous page.
func (s *Store) ListBatches(apiKeyID string, limit int, after string) (*CursorPage, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(s.dataDir)
	if err != nil {
		return nil, err
	}

	var records []BatchRecord
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !isBatchFile(name) {
			continue
		}

		data, err := os.ReadFile(filepath.Join(s.dataDir, name))
		if err != nil {
			continue
		}

		var record BatchRecord
		if err := json.Unmarshal(data, &record); err != nil {
			continue
		}

		if apiKeyID != "" && record.APIKeyID != apiKeyID {
			continue
		}

		records = append(records, record)
	}

	// Sort by created_at DESC + id DESC
	sort.Slice(records, func(i, j int) bool {
		if records[i].CreatedAt != records[j].CreatedAt {
			return records[i].CreatedAt > records[j].CreatedAt
		}
		return records[i].ID > records[j].ID
	})

	// Cursor pagination
	startIdx := 0
	if after != "" {
		for i, r := range records {
			if r.ID == after {
				startIdx = i + 1
				break
			}
		}
	}

	if limit <= 0 {
		limit = 20
	}

	endIdx := startIdx + limit
	hasMore := false
	if endIdx < len(records) {
		hasMore = true
	}
	if endIdx > len(records) {
		endIdx = len(records)
	}

	page := &CursorPage{
		Items:   records[startIdx:endIdx],
		HasMore: hasMore,
	}

	if hasMore && len(page.Items) > 0 {
		page.After = page.Items[len(page.Items)-1].ID
	}

	return page, nil
}

// isBatchFile checks whether a filename is a batch file.
func isBatchFile(name string) bool {
	return strings.HasPrefix(name, "batch-") && strings.HasSuffix(name, ".json")
}

// DeleteBatch deletes a single batch and its checkpoints.
func (s *Store) DeleteBatch(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Delete the checkpoint file
	cpPath := s.checkpointPath(id)
	os.Remove(cpPath)

	// Delete the batch file
	return os.Remove(s.batchPath(id))
}

// DeleteCompletedBatches cleans up completed batches in bulk.
func (s *Store) DeleteCompletedBatches() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.dataDir)
	if err != nil {
		return 0, err
	}

	deleted := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !isBatchFile(name) {
			continue
		}

		data, err := os.ReadFile(filepath.Join(s.dataDir, name))
		if err != nil {
			continue
		}

		var record BatchRecord
		if err := json.Unmarshal(data, &record); err != nil {
			continue
		}

		if record.Status == StatusCompleted {
			// Delete the checkpoint
			os.Remove(s.checkpointPath(record.ID))
			// Delete the batch
			if err := os.Remove(filepath.Join(s.dataDir, name)); err == nil {
				deleted++
			}
		}
	}

	return deleted, nil
}

// --- Checkpoint mechanism ---

// EnsureCheckpoints creates checkpoints in bulk (INSERT OR IGNORE semantics).
func (s *Store) EnsureCheckpoints(batchID string, items []struct {
	LineNumber int
	CustomID   string
}) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	checkpoints, err := s.loadCheckpoints(batchID)
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	now := nowUnix()
	existing := make(map[int]bool)
	for _, cp := range checkpoints {
		existing[cp.LineNumber] = true
	}

	for _, item := range items {
		if existing[item.LineNumber] {
			continue
		}
		checkpoints = append(checkpoints, BatchItemCheckpoint{
			BatchID:    batchID,
			LineNumber: item.LineNumber,
			CustomID:   item.CustomID,
			Status:     CheckpointPending,
			CreatedAt:  now,
			UpdatedAt:  now,
		})
	}

	return s.saveCheckpoints(batchID, checkpoints)
}

// loadCheckpoints loads checkpoints.
func (s *Store) loadCheckpoints(batchID string) ([]BatchItemCheckpoint, error) {
	data, err := os.ReadFile(s.checkpointPath(batchID))
	if err != nil {
		return nil, err
	}
	// Tighten existing file permissions on read (older versions may have written with 0644).
	_ = os.Chmod(s.checkpointPath(batchID), 0o600)
	var checkpoints []BatchItemCheckpoint
	if err := json.Unmarshal(data, &checkpoints); err != nil {
		return nil, err
	}
	return checkpoints, nil
}

// saveCheckpoints saves checkpoints.
func (s *Store) saveCheckpoints(batchID string, checkpoints []BatchItemCheckpoint) error {
	if err := s.ensureDir(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(checkpoints, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.checkpointPath(batchID), data, 0o600); err != nil {
		return err
	}
	if s.onSave != nil {
		s.onSave()
	}
	return nil
}

// CheckpointUpdate is a batch update item for a single checkpoint.
// When Status is CheckpointProcessing, creating a nonexistent checkpoint is allowed (upsert);
// when it is CheckpointCompleted/CheckpointErrored, the checkpoint must already exist.
type CheckpointUpdate struct {
	LineNumber int
	CustomID   string
	Status     CheckpointStatus
	Result     interface{}
	Error      interface{}
}

// ApplyCheckpointUpdates commits multiple checkpoint updates in a single load + save.
//
// When calling MarkCheckpointResult/MarkCheckpointError per line, each line rereads and rewrites the entire
// checkpoint file, so N lines means O(N²) IO; batch handling should use this method to reduce N IO calls to 1.
// The update is all-or-nothing: if any line number does not exist (and is not a processing upsert), nothing is written.
func (s *Store) ApplyCheckpointUpdates(batchID string, updates []CheckpointUpdate) error {
	if len(updates) == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	checkpoints, err := s.loadCheckpoints(batchID)
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	now := nowUnix()
	index := make(map[int]int, len(checkpoints))
	for i := range checkpoints {
		index[checkpoints[i].LineNumber] = i
	}

	// Validate everything first to avoid discovering an invalid line number after a partial write.
	for _, u := range updates {
		if u.Status == CheckpointProcessing {
			continue
		}
		if _, ok := index[u.LineNumber]; !ok {
			return fmt.Errorf("检查点 line %d 不存在", u.LineNumber)
		}
	}

	for _, u := range updates {
		i, ok := index[u.LineNumber]
		if !ok {
			checkpoints = append(checkpoints, BatchItemCheckpoint{
				BatchID:    batchID,
				LineNumber: u.LineNumber,
				CustomID:   u.CustomID,
				Status:     u.Status,
				CreatedAt:  now,
				UpdatedAt:  now,
			})
			index[u.LineNumber] = len(checkpoints) - 1
			continue
		}

		cp := &checkpoints[i]
		cp.Status = u.Status
		cp.UpdatedAt = now
		if u.CustomID != "" {
			cp.CustomID = u.CustomID
		}
		switch u.Status {
		case CheckpointCompleted:
			cp.Result = u.Result
			cp.Error = nil
		case CheckpointErrored:
			cp.Error = u.Error
			cp.Result = nil
		}
	}

	return s.saveCheckpoints(batchID, checkpoints)
}

// MarkCheckpointProcessing marks a checkpoint as processing (single-item convenience method; use ApplyCheckpointUpdates for batch scenarios).
func (s *Store) MarkCheckpointProcessing(batchID string, lineNumber int, customID string) error {
	return s.ApplyCheckpointUpdates(batchID, []CheckpointUpdate{{
		LineNumber: lineNumber,
		CustomID:   customID,
		Status:     CheckpointProcessing,
	}})
}

// MarkCheckpointResult marks a checkpoint as completed (single-item convenience method; use ApplyCheckpointUpdates for batch scenarios).
func (s *Store) MarkCheckpointResult(batchID string, lineNumber int, result interface{}) error {
	return s.ApplyCheckpointUpdates(batchID, []CheckpointUpdate{{
		LineNumber: lineNumber,
		Status:     CheckpointCompleted,
		Result:     result,
	}})
}

// MarkCheckpointError marks a checkpoint as errored (single-item convenience method; use ApplyCheckpointUpdates for batch scenarios).
func (s *Store) MarkCheckpointError(batchID string, lineNumber int, errResult interface{}) error {
	return s.ApplyCheckpointUpdates(batchID, []CheckpointUpdate{{
		LineNumber: lineNumber,
		Status:     CheckpointErrored,
		Error:      errResult,
	}})
}

// ListCheckpoints lists all checkpoints (sorted by line number).
func (s *Store) ListCheckpoints(batchID string) ([]BatchItemCheckpoint, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	checkpoints, err := s.loadCheckpoints(batchID)
	if err != nil {
		return nil, err
	}

	sort.Slice(checkpoints, func(i, j int) bool {
		return checkpoints[i].LineNumber < checkpoints[j].LineNumber
	})

	return checkpoints, nil
}

// GetPendingCheckpoints gets the pending checkpoints (used for resuming from a breakpoint).
func (s *Store) GetPendingCheckpoints(batchID string) ([]BatchItemCheckpoint, error) {
	all, err := s.ListCheckpoints(batchID)
	if err != nil {
		return nil, err
	}

	var pending []BatchItemCheckpoint
	for _, cp := range all {
		if cp.Status == CheckpointPending || cp.Status == CheckpointProcessing {
			pending = append(pending, cp)
		}
	}
	return pending, nil
}

// batchIDCounter is a counter that keeps IDs unique within the same second.
var batchIDCounter uint64

// generateBatchID generates a unique batch ID.
func generateBatchID() string {
	seq := atomic.AddUint64(&batchIDCounter, 1)
	return fmt.Sprintf("batch_%d_%d", time.Now().Unix(), seq)
}
