package gateway

// ENH-8 batch supplemental tests: covers the uncovered branches of the handler / create / run / ID / JSON helper functions in batch.go.
// It injects an in-process fake by replacing the package-level batchServeItem, avoiding dependence on the real upstream network.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func newBatchTestService() *Service {
	return &Service{accessToken: "batch-token", batchMgr: newBatchManager()}
}

// withBatchServeItem replaces batchServeItem with a fake single-item executor and restores it after the test.
func withBatchServeItem(t *testing.T, fn func(path string, body []byte, token string) (int, []byte)) {
	t.Helper()
	orig := batchServeItem
	batchServeItem = func(_ *Service, path string, body []byte, token string) (int, []byte) {
		return fn(path, body, token)
	}
	t.Cleanup(func() { batchServeItem = orig })
}

func batchRequest(method, path, body, token string) *http.Request {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func waitBatchStatus(t *testing.T, mgr *batchManager, id, want string) *batchJob {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		job, ok := mgr.get(id)
		if ok {
			snap := job.snapshot()
			if snap.Status == want {
				return snap
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("batch %s did not reach status %q in time", id, want)
	return nil
}

func TestBatchRootUnauthorizedAndMethod(t *testing.T) {
	svc := newBatchTestService()

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rec := httptest.NewRecorder()
		svc.handleBatchRoot(rec, batchRequest(method, "/v1/batches", "", ""))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s without token: status = %d, want 401", method, rec.Code)
		}
	}

	rec := httptest.NewRecorder()
	svc.handleBatchRoot(rec, batchRequest(http.MethodPut, "/v1/batches", "", "batch-token"))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT status = %d, want 405", rec.Code)
	}
}

func TestBatchRootListEmpty(t *testing.T) {
	svc := newBatchTestService()
	rec := httptest.NewRecorder()
	svc.handleBatchRoot(rec, batchRequest(http.MethodGet, "/v1/batches", "", "batch-token"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content-type = %q", ct)
	}
	var payload struct {
		Object string     `json:"object"`
		Data   []batchJob `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if payload.Object != "list" || len(payload.Data) != 0 {
		t.Fatalf("unexpected list payload: %+v", payload)
	}
}

// TestCreateBatchRunsToCompletion covers createBatch + runBatch success/failure aggregation, the default URL, and token pass-through.
func TestCreateBatchRunsToCompletion(t *testing.T) {
	svc := newBatchTestService()

	var tokenMu sync.Mutex
	var tokenSeen string
	withBatchServeItem(t, func(path string, body []byte, token string) (int, []byte) {
		tokenMu.Lock()
		tokenSeen = token
		tokenMu.Unlock()
		if strings.Contains(string(body), "fail") {
			return http.StatusBadGateway, []byte("  upstream down  ")
		}
		if path == "/v1/embeddings" {
			return http.StatusOK, []byte(`{"data":[]}`)
		}
		return http.StatusOK, []byte(`{"ok":true}`)
	})

	body := `{"requests":[
		{"custom_id":"ok","url":"/v1/chat/completions","body":{"model":"m"}},
		{"custom_id":"bad","url":"/v1/embeddings","body":{"fail":true}},
		{"custom_id":"default-url","body":{"model":"m"}}
	]}`
	rec := httptest.NewRecorder()
	svc.handleBatchRoot(rec, batchRequest(http.MethodPost, "/v1/batches", body, "batch-token"))
	if rec.Code != http.StatusOK {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var created batchJob
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created job: %v", err)
	}
	if created.Status != batchStatusInProgress || created.Total != 3 {
		t.Fatalf("unexpected created job: id=%s status=%s total=%d", created.ID, created.Status, created.Total)
	}

	snap := waitBatchStatus(t, svc.batchMgr, created.ID, batchStatusCompleted)
	if snap.Completed != 3 || snap.Failed != 1 || snap.CompletedAt == 0 {
		t.Fatalf("unexpected final job: %+v", snap)
	}
	byID := map[string]batchResult{}
	for _, res := range snap.Results {
		byID[res.CustomID] = res
	}
	if got := byID["ok"]; got.Status != http.StatusOK || len(got.Response) == 0 || got.Error != "" {
		t.Fatalf("unexpected ok result: %+v", got)
	}
	if got := byID["bad"]; got.Status != http.StatusBadGateway || got.Error != "upstream down" {
		t.Fatalf("unexpected failed result: %+v", got)
	}
	if _, ok := byID["default-url"]; !ok {
		t.Fatal("item without url must default to /v1/chat/completions")
	}
	tokenMu.Lock()
	gotToken := tokenSeen
	tokenMu.Unlock()
	if gotToken != "batch-token" {
		t.Fatalf("token not propagated to batch item: %q", gotToken)
	}

	// The job should now be visible via the list endpoint
	listRec := httptest.NewRecorder()
	svc.handleBatchRoot(listRec, batchRequest(http.MethodGet, "/v1/batches", "", "batch-token"))
	var listed struct {
		Data []batchJob `json:"data"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Data) != 1 || listed.Data[0].ID != created.ID {
		t.Fatalf("unexpected listed jobs: %+v", listed.Data)
	}
}

func TestCreateBatchValidationErrors(t *testing.T) {
	svc := newBatchTestService()

	tooMany := func() string {
		var b strings.Builder
		b.WriteString(`{"requests":[`)
		for i := 0; i <= maxBatchItems; i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, `{"custom_id":"c%d","body":{"model":"m"}}`, i)
		}
		b.WriteString(`]}`)
		return b.String()
	}()

	cases := []struct {
		name       string
		body       string
		wantSubstr string
	}{
		{"invalid-json", `{`, "invalid JSON body"},
		{"empty", `{}`, "batch requests are empty"},
		{"too-many", tooMany, fmt.Sprintf("batch exceeds %d items", maxBatchItems)},
		{"unsupported-endpoint", `{"requests":[{"custom_id":"x","url":"/v1/images/generations","body":{"model":"m"}}]}`, "not supported in batch mode"},
		{"empty-body", `{"requests":[{"custom_id":"x","url":"/v1/chat/completions"}]}`, `has empty body`},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		svc.handleBatchRoot(rec, batchRequest(http.MethodPost, "/v1/batches", tc.body, "batch-token"))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (body=%s)", tc.name, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), tc.wantSubstr) {
			t.Fatalf("%s: body %q does not contain %q", tc.name, rec.Body.String(), tc.wantSubstr)
		}
	}
}

func TestBatchSubUnauthorized(t *testing.T) {
	svc := newBatchTestService()
	rec := httptest.NewRecorder()
	svc.handleBatchSub(rec, batchRequest(http.MethodGet, "/v1/batches/b1", "", ""))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestBatchSubIDRequiredAndNotFound(t *testing.T) {
	svc := newBatchTestService()

	rec := httptest.NewRecorder()
	svc.handleBatchSub(rec, batchRequest(http.MethodGet, "/v1/batches/", "", "batch-token"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing id status = %d, want 400", rec.Code)
	}

	rec = httptest.NewRecorder()
	svc.handleBatchSub(rec, batchRequest(http.MethodGet, "/v1/batches/does-not-exist", "", "batch-token"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown id status = %d, want 404", rec.Code)
	}
}

func TestBatchSubGetDeleteAndOutput(t *testing.T) {
	svc := newBatchTestService()
	job := &batchJob{
		ID:        "b-sub",
		Status:    batchStatusCompleted,
		Total:     2,
		Completed: 2,
		Failed:    1,
		Results: []batchResult{
			{CustomID: "a", Status: http.StatusOK, Response: json.RawMessage(`{"ok":true}`)},
			{CustomID: "b", Status: http.StatusBadGateway, Error: "boom"},
		},
	}
	svc.batchMgr.put(job)

	// GET a single job
	rec := httptest.NewRecorder()
	svc.handleBatchSub(rec, batchRequest(http.MethodGet, "/v1/batches/b-sub", "", "batch-token"))
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d, want 200", rec.Code)
	}
	var got batchJob
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != "b-sub" || len(got.Results) != 2 {
		t.Fatalf("unexpected job: id=%s results=%d", got.ID, len(got.Results))
	}

	// output: NDJSON download
	rec = httptest.NewRecorder()
	svc.handleBatchSub(rec, batchRequest(http.MethodGet, "/v1/batches/b-sub/output", "", "batch-token"))
	if rec.Code != http.StatusOK {
		t.Fatalf("output status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/x-ndjson" {
		t.Fatalf("output content-type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, `b-sub.jsonl`) {
		t.Fatalf("output content-disposition = %q", cd)
	}
	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("output lines = %d, want 2 (%q)", len(lines), rec.Body.String())
	}
	for _, line := range lines {
		var res batchResult
		if err := json.Unmarshal([]byte(line), &res); err != nil {
			t.Fatalf("output line is not valid JSON: %v (%q)", err, line)
		}
	}

	// Invalid action/method combination
	rec = httptest.NewRecorder()
	svc.handleBatchSub(rec, batchRequest(http.MethodPost, "/v1/batches/b-sub", "", "batch-token"))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST sub status = %d, want 405", rec.Code)
	}
	rec = httptest.NewRecorder()
	svc.handleBatchSub(rec, batchRequest(http.MethodGet, "/v1/batches/b-sub/unknown", "", "batch-token"))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unknown action status = %d, want 405", rec.Code)
	}

	// After DELETE it can no longer be queried
	rec = httptest.NewRecorder()
	svc.handleBatchSub(rec, batchRequest(http.MethodDelete, "/v1/batches/b-sub", "", "batch-token"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deleted":true`) {
		t.Fatalf("delete status = %d body = %s", rec.Code, rec.Body.String())
	}
	if _, ok := svc.batchMgr.get("b-sub"); ok {
		t.Fatal("job should be removed after DELETE")
	}
}

func TestRunBatchAggregatesResults(t *testing.T) {
	svc := newBatchTestService()
	withBatchServeItem(t, func(_ string, body []byte, _ string) (int, []byte) {
		if strings.Contains(string(body), "fail") {
			return http.StatusInternalServerError, []byte("   service error   ")
		}
		return http.StatusOK, []byte(`{"ok":true}`)
	})

	job := &batchJob{ID: "run", Status: batchStatusInProgress, Total: 2}
	svc.runBatch(job, []batchItem{
		{CustomID: "a", URL: "/v1/rerank", Body: json.RawMessage(`{"model":"m"}`)},
		{CustomID: "b", URL: "/v1/embeddings", Body: json.RawMessage(`{"fail":true}`)},
	}, "tok")

	snap := job.snapshot()
	if snap.Status != batchStatusCompleted || snap.Completed != 2 || snap.Failed != 1 {
		t.Fatalf("unexpected job snapshot: %+v", snap)
	}
	if snap.CompletedAt == 0 {
		t.Fatal("CompletedAt must be set")
	}
	var failed *batchResult
	for i := range snap.Results {
		if snap.Results[i].CustomID == "b" {
			failed = &snap.Results[i]
		}
	}
	if failed == nil || failed.Error != "service error" || len(failed.Response) != 0 {
		t.Fatalf("unexpected failed result: %+v", failed)
	}
}

func TestNewBatchIDAndRandFailure(t *testing.T) {
	id := newBatchID()
	if !strings.HasPrefix(id, "batch_") || len(id) != len("batch_")+16 {
		t.Fatalf("unexpected batch id: %q", id)
	}

	orig := batchIDRandRead
	batchIDRandRead = func([]byte) (int, error) { return 0, errors.New("entropy exhausted") }
	t.Cleanup(func() { batchIDRandRead = orig })

	fallback := newBatchID()
	if !strings.HasPrefix(fallback, "batch_") {
		t.Fatalf("unexpected fallback batch id: %q", fallback)
	}
	var unix int64
	if _, err := fmt.Sscanf(fallback, "batch_%d", &unix); err != nil || unix <= 0 {
		t.Fatalf("fallback id should embed a unix-nano timestamp: %q", fallback)
	}
}

func TestBatchManagerDeleteMissing(t *testing.T) {
	m := newBatchManager()
	if m.delete("nope") {
		t.Fatal("delete on missing job must return false")
	}
}

func TestWriteJSONHelper(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusTeapot, map[string]any{"ok": true})
	if rec.Code != http.StatusTeapot {
		t.Fatalf("status = %d, want 418", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content-type = %q", ct)
	}
	if !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}

func TestCreateBatchReadBodyFailure(t *testing.T) {
	svc := newBatchTestService()
	req := httptest.NewRequest(http.MethodPost, "/v1/batches", errReader{})
	req.Header.Set("Authorization", "Bearer batch-token")
	rec := httptest.NewRecorder()
	svc.createBatch(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("read failure status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Failed to read request body") {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}

// errReader always returns a read error, used to cover the request-body read failure branch.
type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

// TestBatchServeItemDefault covers the default implementation of batchServeItem (unsupported paths return 404 directly).
func TestBatchServeItemDefault(t *testing.T) {
	status, body := batchServeItem(&Service{}, "/v1/unsupported", []byte(`{}`), "tok")
	if status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body=%s)", status, body)
	}
}

func TestParseBatchItemsEdgeCases(t *testing.T) {
	if _, err := parseBatchItems([]byte(`{`)); err == nil {
		t.Fatal("invalid JSON must return an error")
	}

	items, err := parseBatchItems([]byte(`{}`))
	if err != nil || items != nil {
		t.Fatalf("empty payload must yield nil items: items=%v err=%v", items, err)
	}

	// Empty and blank lines are skipped
	body := []byte(`{"input":"  \n{\"custom_id\":\"a\",\"body\":{\"model\":\"m\"}}\n\n"}`)
	items, err = parseBatchItems(body)
	if err != nil || len(items) != 1 || items[0].CustomID != "a" {
		t.Fatalf("unexpected JSONL parse: items=%+v err=%v", items, err)
	}

	// Invalid JSONL line
	if _, err := parseBatchItems([]byte(`{"input":"not-json"}`)); err == nil {
		t.Fatal("invalid input line must return an error")
	}

	// requests takes precedence over input
	both := []byte(`{"requests":[{"custom_id":"req"}],"input":"{\"custom_id\":\"line\"}"}`)
	items, err = parseBatchItems(both)
	if err != nil || len(items) != 1 || items[0].CustomID != "req" {
		t.Fatalf("requests must take precedence: items=%+v err=%v", items, err)
	}
}
