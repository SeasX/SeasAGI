package gateway

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ENH-8 T2：本地批量任务。
// 不走上游 Batch API，而是在本机以固定并发调用自身网关，
// 复用完整鉴权/限流/治理/记账链路，job 状态保存在内存中，结果可直接下载。

const (
	batchStatusInProgress = "in_progress"
	batchStatusCompleted  = "completed"

	maxBatchItems       = 1000
	defaultBatchWorkers = 3
)

// batchItem 是一条批量请求。
type batchItem struct {
	CustomID string          `json:"custom_id"`
	URL      string          `json:"url"`
	Body     json.RawMessage `json:"body"`
}

// batchResult 是单条请求的执行结果。
type batchResult struct {
	CustomID string          `json:"custom_id"`
	Status   int             `json:"status"`
	Response json.RawMessage `json:"response,omitempty"`
	Error    string          `json:"error,omitempty"`
}

// batchJob 是一个批量任务的状态快照。
type batchJob struct {
	mu          sync.Mutex
	ID          string        `json:"id"`
	Status      string        `json:"status"`
	Total       int           `json:"total"`
	Completed   int           `json:"completed"`
	Failed      int           `json:"failed"`
	CreatedAt   int64         `json:"created_at"`
	CompletedAt int64         `json:"completed_at,omitempty"`
	Results     []batchResult `json:"results,omitempty"`
}

// snapshot 返回加锁后的浅拷贝，避免读写并发（不复制 mutex）。
func (j *batchJob) snapshot() *batchJob {
	j.mu.Lock()
	defer j.mu.Unlock()
	return &batchJob{
		ID:          j.ID,
		Status:      j.Status,
		Total:       j.Total,
		Completed:   j.Completed,
		Failed:      j.Failed,
		CreatedAt:   j.CreatedAt,
		CompletedAt: j.CompletedAt,
		Results:     append([]batchResult(nil), j.Results...),
	}
}

type batchManager struct {
	mu   sync.RWMutex
	jobs map[string]*batchJob
}

func newBatchManager() *batchManager {
	return &batchManager{jobs: make(map[string]*batchJob)}
}

func (m *batchManager) put(job *batchJob) {
	m.mu.Lock()
	m.jobs[job.ID] = job
	m.mu.Unlock()
}

func (m *batchManager) get(id string) (*batchJob, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	job, ok := m.jobs[id]
	return job, ok
}

func (m *batchManager) list() []*batchJob {
	m.mu.RLock()
	jobs := make([]*batchJob, 0, len(m.jobs))
	for _, job := range m.jobs {
		jobs = append(jobs, job)
	}
	m.mu.RUnlock()

	out := make([]*batchJob, 0, len(jobs))
	for _, job := range jobs {
		out = append(out, job.snapshot())
	}
	return out
}

func (m *batchManager) delete(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.jobs[id]; !ok {
		return false
	}
	delete(m.jobs, id)
	return true
}

// handleBatchRoot 处理 POST /v1/batches（创建）与 GET /v1/batches（列表）。
func (s *Service) handleBatchRoot(w http.ResponseWriter, r *http.Request) {
	if !s.validateToken(r) {
		writeJSONError(w, http.StatusUnauthorized, "Invalid access token")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": s.batchMgr.list()})
	case http.MethodPost:
		s.createBatch(w, r)
	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleBatchSub 处理 /v1/batches/{id} 与 /v1/batches/{id}/output。
func (s *Service) handleBatchSub(w http.ResponseWriter, r *http.Request) {
	if !s.validateToken(r) {
		writeJSONError(w, http.StatusUnauthorized, "Invalid access token")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/v1/batches/")
	id, action, _ := strings.Cut(rest, "/")
	id = strings.TrimSpace(id)
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "batch id is required")
		return
	}
	job, ok := s.batchMgr.get(id)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "batch not found")
		return
	}
	snap := job.snapshot()

	switch {
	case action == "" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, snap)
	case action == "" && r.Method == http.MethodDelete:
		s.batchMgr.delete(id)
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
	case action == "output" && r.Method == http.MethodGet:
		var buf bytes.Buffer
		for _, res := range snap.Results {
			line, _ := json.Marshal(res)
			buf.Write(line)
			buf.WriteByte('\n')
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", id+".jsonl"))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(buf.Bytes())
	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Service) createBatch(w http.ResponseWriter, r *http.Request) {
	bodyBytes, ok := readLimitedBody(w, r, maxJSONRequestBody)
	if !ok {
		return
	}
	items, err := parseBatchItems(bodyBytes)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(items) == 0 {
		writeJSONError(w, http.StatusBadRequest, "batch requests are empty")
		return
	}
	if len(items) > maxBatchItems {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("batch exceeds %d items", maxBatchItems))
		return
	}
	for i := range items {
		if items[i].URL == "" {
			items[i].URL = "/v1/chat/completions"
		}
		if !isBatchSupportedEndpoint(items[i].URL) {
			writeUnsupportedEndpoint(w, items[i].URL)
			return
		}
		if len(items[i].Body) == 0 {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("item %q has empty body", items[i].CustomID))
			return
		}
	}

	token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	job := &batchJob{
		ID:        newBatchID(),
		Status:    batchStatusInProgress,
		Total:     len(items),
		CreatedAt: time.Now().Unix(),
	}
	s.batchMgr.put(job)

	go s.runBatch(job, items, token)
	writeJSON(w, http.StatusOK, job.snapshot())
}

// runBatch 以固定并发执行批量请求，并回写 job 状态。
func (s *Service) runBatch(job *batchJob, items []batchItem, token string) {
	workers := defaultBatchWorkers
	if len(items) < workers {
		workers = len(items)
	}
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup

	for _, item := range items {
		wg.Add(1)
		sem <- struct{}{}
		go func(item batchItem) {
			defer wg.Done()
			defer func() { <-sem }()

			status, resp := s.ServeGatewayRequest(item.URL, item.Body, token)
			res := batchResult{CustomID: item.CustomID, Status: status}
			if status >= 400 {
				res.Error = strings.TrimSpace(string(resp))
			} else {
				res.Response = resp
			}

			job.mu.Lock()
			job.Results = append(job.Results, res)
			job.Completed++
			if status >= 400 {
				job.Failed++
			}
			job.mu.Unlock()
		}(item)
	}
	wg.Wait()

	job.mu.Lock()
	job.Status = batchStatusCompleted
	job.CompletedAt = time.Now().Unix()
	job.mu.Unlock()
}

// parseBatchItems 支持两种输入：
//  1. {"requests":[{"custom_id","url","body"}]}
//  2. {"input":"<JSONL，每行一条 {custom_id,url,body}>"}
func parseBatchItems(body []byte) ([]batchItem, error) {
	var payload struct {
		Requests []batchItem `json:"requests"`
		Input    string      `json:"input"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("invalid JSON body")
	}
	if len(payload.Requests) > 0 {
		return payload.Requests, nil
	}
	if strings.TrimSpace(payload.Input) == "" {
		return nil, nil
	}
	items := make([]batchItem, 0)
	for _, line := range strings.Split(payload.Input, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var item batchItem
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			return nil, fmt.Errorf("invalid input line: %v", err)
		}
		items = append(items, item)
	}
	return items, nil
}

func isBatchSupportedEndpoint(url string) bool {
	switch url {
	case "/v1/chat/completions", "/v1/rerank", "/v1/embeddings":
		return true
	}
	return false
}

// writeUnsupportedEndpoint 是批量任务的端点级错误，放在这里复用 handler_modal 的实现。
func writeUnsupportedEndpoint(w http.ResponseWriter, endpoint string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message":  fmt.Sprintf("endpoint %s is not supported in batch mode", endpoint),
			"type":     "invalid_request_error",
			"code":     "unsupported_endpoint",
			"endpoint": endpoint,
		},
	})
}

func newBatchID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("batch_%d", time.Now().UnixNano())
	}
	return "batch_" + hex.EncodeToString(buf)
}

// writeJSON 是简单 JSON 响应助手。
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
