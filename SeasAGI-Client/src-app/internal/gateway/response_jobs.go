package gateway

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/responses"
)

const responseJobBatch = 4

// responseJobWorkerInterval is the worker polling interval; tests can increase it to avoid racing with explicit execution.
var responseJobWorkerInterval = time.Second

// handleBackgroundResponse enqueues a Responses request with background=true and returns 202 immediately.
// The request body is stored only in a local 0600 file and cleared as soon as the job completes.
func (s *Service) handleBackgroundResponse(w http.ResponseWriter, r *http.Request, rawBody map[string]any) {
	if s.responseJobs == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "background responses are unavailable")
		return
	}
	if stream, _ := rawBody["stream"].(bool); stream {
		writeJSONError(w, http.StatusBadRequest, "background responses do not support streaming")
		return
	}
	delete(rawBody, "background")
	rawBody["stream"] = false
	body, err := json.Marshal(rawBody)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid responses payload")
		return
	}
	model, _ := rawBody["model"].(string)
	job := s.responseJobs.Create(model, body)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id":         job.ID,
		"object":     "response",
		"status":     responses.JobQueued,
		"model":      model,
		"created_at": job.CreatedAt,
	})
}

// startResponseJobWorker starts the local background task worker (once only).
func (s *Service) startResponseJobWorker() {
	if s.responseJobs == nil {
		return
	}
	s.responseJobOnce.Do(func() {
		// Read the interval here, not inside the goroutine: a worker that starts late must not read
		// the package variable while a later test overrides it (data race under -race).
		interval := responseJobWorkerInterval
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for range ticker.C {
				s.runResponseJobsOnce()
			}
		}()
	})
}

// runResponseJobsOnce processes one batch of queued jobs; returns the number actually processed (tests can call it directly).
func (s *Service) runResponseJobsOnce() int {
	if s.responseJobs == nil {
		return 0
	}
	done := 0
	for done < responseJobBatch {
		job, ok := s.responseJobs.ClaimNext()
		if !ok {
			break
		}
		status, result, errMsg := s.executeResponseJob(job)
		s.responseJobs.Finish(job.ID, status, result, errMsg)
		done++
	}
	s.responseJobs.Purge(time.Now().UTC().Add(-responses.JobRetention))
	return done
}

// executeResponseJob reuses the main path to run one non-streaming Responses request.
func (s *Service) executeResponseJob(job responses.Job) (string, []byte, string) {
	token := s.localAccessToken()
	if token == "" {
		return responses.JobFailed, nil, "gateway access token unavailable"
	}
	status, body := s.ServeGatewayRequest("/v1/responses", job.Body, token)
	if status >= http.StatusBadRequest {
		logging.Warningf("background response job %s failed: status=%d", job.ID, status)
		return responses.JobFailed, nil, truncateJobError(string(body))
	}
	if len(body) > responses.MaxJobResultBytes {
		return responses.JobFailed, nil, "response result exceeds size limit"
	}
	return responses.JobSucceeded, body, ""
}

func (s *Service) localAccessToken() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.accessToken
}

// LocalAccessToken exposes the bearer token for in-process callers that drive the local endpoint
// (for example the RouterBench harness); it must never be returned to the UI.
func (s *Service) LocalAccessToken() string { return s.localAccessToken() }

// handleResponseByID handles GET /v1/responses/{id} and POST /v1/responses/{id}/cancel.
func (s *Service) handleResponseByID(w http.ResponseWriter, r *http.Request) {
	if !s.validateToken(r) {
		writeJSONError(w, http.StatusUnauthorized, "Invalid access token")
		return
	}
	trimmed := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1/responses/"), "/")
	if trimmed == "" {
		writeJSONError(w, http.StatusNotFound, "response not found")
		return
	}
	parts := strings.Split(trimmed, "/")
	id := parts[0]
	if s.responseJobs == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "background responses are unavailable")
		return
	}

	if len(parts) == 2 && parts[1] == "cancel" {
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "use POST to cancel")
			return
		}
		if s.responseJobs.Cancel(id) {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "object": "response", "status": "cancelled"})
			return
		}
		if _, ok := s.responseJobs.Get(id); !ok {
			writeJSONError(w, http.StatusNotFound, "response not found")
			return
		}
		writeJSONError(w, http.StatusConflict, "response can no longer be cancelled")
		return
	}

	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "use GET to read a response")
		return
	}
	job, ok := s.responseJobs.Get(id)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "response not found")
		return
	}
	s.writeResponseJob(w, job)
}

func (s *Service) writeResponseJob(w http.ResponseWriter, job responses.Job) {
	w.Header().Set("Content-Type", "application/json")
	if job.Status == responses.JobSucceeded && len(job.Result) > 0 {
		var out map[string]any
		if err := json.Unmarshal(job.Result, &out); err == nil {
			out["id"] = job.ID
			out["status"] = "completed"
			_ = json.NewEncoder(w).Encode(out)
			return
		}
	}
	payload := map[string]any{
		"id":         job.ID,
		"object":     "response",
		"status":     externalJobStatus(job.Status),
		"model":      job.Model,
		"created_at": job.CreatedAt,
		"updated_at": job.UpdatedAt,
	}
	if job.Error != "" {
		payload["error"] = map[string]any{"message": job.Error}
	}
	_ = json.NewEncoder(w).Encode(payload)
}

func externalJobStatus(status string) string {
	switch status {
	case responses.JobQueued:
		return "queued"
	case responses.JobRunning:
		return "in_progress"
	case responses.JobSucceeded:
		return "completed"
	case responses.JobFailed:
		return "failed"
	case responses.JobCancelled:
		return "cancelled"
	default:
		return status
	}
}

func truncateJobError(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 2000 {
		return value[:2000]
	}
	return value
}
