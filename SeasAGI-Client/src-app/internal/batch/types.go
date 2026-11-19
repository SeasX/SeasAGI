// Package batch provides a filesystem persistence implementation for the Batch API (batch records and per-line checkpoints).
//
// Status: experimental, not wired into the production path: no route, executor, or
// command in the repo references this package, only its own tests. Do not expose it externally as a "usable Batch API".
// Before reuse, the following must be added:
//  1. Cross-process write locking and atomic writes (currently only in-process mutex; multiple instances will overwrite each other);
//  2. Expiration cleanup and disk quotas (DeleteCompletedBatches must be invoked by an external timer);
//  3. Per-line handling should switch to ApplyCheckpointUpdates batch commits to avoid one load+save per line.
package batch

import "time"

// BatchStatus is the batch status type.
type BatchStatus string

const (
	StatusValidating BatchStatus = "validating"
	StatusFailed     BatchStatus = "failed"
	StatusInProgress BatchStatus = "in_progress"
	StatusFinalizing BatchStatus = "finalizing"
	StatusCompleted  BatchStatus = "completed"
	StatusExpired    BatchStatus = "expired"
	StatusCancelling BatchStatus = "cancelling"
	StatusCancelled  BatchStatus = "cancelled"
)

// CheckpointStatus is the checkpoint status.
type CheckpointStatus string

const (
	CheckpointPending    CheckpointStatus = "pending"
	CheckpointProcessing CheckpointStatus = "processing"
	CheckpointCompleted  CheckpointStatus = "completed"
	CheckpointErrored    CheckpointStatus = "errored"
)

// BatchRecord is a batch record.
type BatchRecord struct {
	ID                     string                 `json:"id"`
	Endpoint               string                 `json:"endpoint"`
	CompletionWindow       string                 `json:"completion_window"`
	Status                 BatchStatus            `json:"status"`
	InputFileID            string                 `json:"input_file_id"`
	OutputFileID           string                 `json:"output_file_id,omitempty"`
	ErrorFileID            string                 `json:"error_file_id,omitempty"`
	CreatedAt              int64                  `json:"created_at"`
	InProgressAt           int64                  `json:"in_progress_at,omitempty"`
	ExpiresAt              int64                  `json:"expires_at,omitempty"`
	FinalizingAt           int64                  `json:"finalizing_at,omitempty"`
	CompletedAt            int64                  `json:"completed_at,omitempty"`
	FailedAt               int64                  `json:"failed_at,omitempty"`
	ExpiredAt              int64                  `json:"expired_at,omitempty"`
	CancellingAt           int64                  `json:"cancelling_at,omitempty"`
	CancelledAt            int64                  `json:"cancelled_at,omitempty"`
	RequestCountsTotal     int                    `json:"request_counts_total"`
	RequestCountsCompleted int                    `json:"request_counts_completed"`
	RequestCountsFailed    int                    `json:"request_counts_failed"`
	Metadata               map[string]interface{} `json:"metadata,omitempty"`
	APIKeyID               string                 `json:"api_key_id,omitempty"`
	Errors                 interface{}            `json:"errors,omitempty"`
	Model                  string                 `json:"model,omitempty"`
	Usage                  interface{}            `json:"usage,omitempty"`
}

// BatchItemCheckpoint is a checkpoint record (supports resuming from a breakpoint).
type BatchItemCheckpoint struct {
	BatchID    string           `json:"batch_id"`
	LineNumber int              `json:"line_number"`
	CustomID   string           `json:"custom_id,omitempty"`
	Status     CheckpointStatus `json:"status"`
	Result     interface{}      `json:"result,omitempty"`
	Error      interface{}      `json:"error,omitempty"`
	CreatedAt  int64            `json:"created_at"`
	UpdatedAt  int64            `json:"updated_at"`
}

// CursorPage is a cursor pagination result.
type CursorPage struct {
	Items   []BatchRecord `json:"items"`
	After   string        `json:"after,omitempty"` // cursor for the next page (ID of the last item)
	HasMore bool          `json:"has_more"`
}

// ValidTransitions are the state machine's valid transitions.
var ValidTransitions = map[BatchStatus][]BatchStatus{
	StatusValidating: {StatusInProgress, StatusFailed},
	StatusInProgress: {StatusFinalizing, StatusFailed, StatusCancelling},
	StatusFinalizing: {StatusCompleted, StatusFailed},
	StatusCancelling: {StatusCancelled},
	StatusCompleted:  {}, // terminal state
	StatusFailed:     {}, // terminal state
	StatusExpired:    {}, // terminal state
	StatusCancelled:  {}, // terminal state
}

// IsValidTransition checks whether a state transition is valid.
func IsValidTransition(from, to BatchStatus) bool {
	if from == to {
		return true
	}
	allowed, ok := ValidTransitions[from]
	if !ok {
		return false
	}
	for _, s := range allowed {
		if s == to {
			return true
		}
	}
	return false
}

// nowUnix returns the current Unix timestamp.
func nowUnix() int64 {
	return time.Now().Unix()
}
