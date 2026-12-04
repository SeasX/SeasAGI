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

// responseJobWorkerInterval 是 worker 轮询间隔；测试可调大以避免与显式执行竞争。
var responseJobWorkerInterval = time.Second

// handleBackgroundResponse 把 background=true 的 Responses 请求入队，并立即返回 202。
// 请求体只保存在本地 0600 文件中，任务完成后立即清除。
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

// startResponseJobWorker 启动本地后台任务 worker（只启动一次）。
func (s *Service) startResponseJobWorker() {
	if s.responseJobs == nil {
		return
	}
	s.responseJobOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(responseJobWorkerInterval)
			defer ticker.Stop()
			for range ticker.C {
				s.runResponseJobsOnce()
			}
		}()
	})
}

// runResponseJobsOnce 处理一批排队任务；返回实际处理数量（测试可直接调用）。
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

// executeResponseJob 复用主链路执行一次非流式 Responses 请求。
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

// handleResponseByID 处理 GET /v1/responses/{id} 与 POST /v1/responses/{id}/cancel。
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
