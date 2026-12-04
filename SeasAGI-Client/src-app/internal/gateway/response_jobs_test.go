package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/responses"
)

func disableResponseWorker(t *testing.T) {
	t.Helper()
	previous := responseJobWorkerInterval
	responseJobWorkerInterval = time.Hour
	t.Cleanup(func() { responseJobWorkerInterval = previous })
}

func writeResponsesConfig(t *testing.T, upstreams ...string) string {
	t.Helper()
	channels := make([]map[string]any, 0, len(upstreams))
	ids := []string{"chan-a", "chan-b"}
	for i, upstream := range upstreams {
		channels = append(channels, map[string]any{
			"channel_id":    ids[i],
			"channel_type":  "byok",
			"provider_type": "openai",
			"display_name":  ids[i],
			"base_url":      upstream,
			"enabled":       true,
			"health_status": "healthy",
			"weight":        1,
		})
	}
	state := map[string]any{
		"config": map[string]any{
			"default_model":    "test-model",
			"routing_strategy": "fallback",
		},
		"channels": channels,
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func postResponses(t *testing.T, svc *Service, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+integrationAccessToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	svc.handleResponses(rec, req)
	return rec
}

func responseID(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v body=%s", err, rec.Body.String())
	}
	id, _ := out["id"].(string)
	if id == "" {
		t.Fatalf("response has no id: %s", rec.Body.String())
	}
	return id
}

// newStreamingUpstream returns a fake upstream that answers /v1/chat/completions with an SSE stream.
func newStreamingUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"chatcmpl-stream\",\"choices\":[{\"delta\":{\"content\":\"streamed\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// sseEventResponseID extracts response.id from the first SSE event of the given type.
func sseEventResponseID(t *testing.T, stream, eventType string) string {
	t.Helper()
	for _, line := range strings.Split(stream, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var event map[string]any
		if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &event) != nil {
			continue
		}
		if kind, _ := event["type"].(string); kind != eventType {
			continue
		}
		if resp, ok := event["response"].(map[string]any); ok {
			if id, _ := resp["id"].(string); id != "" {
				return id
			}
		}
	}
	t.Fatalf("event %s has no response.id: %s", eventType, stream)
	return ""
}

func (r *recordingUpstream) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.bodies)
}

func TestResponsesRecordsBinding(t *testing.T) {
	srvA, _ := newRecordingUpstream(t, "/v1/chat/completions", "reply")
	svc := newIntegrationGateway(t, writeResponsesConfig(t, srvA.URL, srvA.URL))

	rec := postResponses(t, svc, `{"model":"test-model","input":"hello"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	id := responseID(t, rec)
	binding, ok := svc.responseBindings.Get(id)
	if !ok || binding.ChannelID == "" || binding.Model != "test-model" {
		t.Fatalf("binding not recorded: %+v ok=%v", binding, ok)
	}
}

func TestResponsesStreamingRecordsBinding(t *testing.T) {
	srv := newStreamingUpstream(t)
	svc := newIntegrationGateway(t, writeResponsesConfig(t, srv.URL, srv.URL))

	rec := postResponses(t, svc, `{"model":"test-model","input":"hello","stream":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	id := sseEventResponseID(t, rec.Body.String(), "response.created")
	binding, ok := svc.responseBindings.Get(id)
	if !ok || binding.ChannelID == "" || binding.Model != "test-model" {
		t.Fatalf("streaming binding not recorded: %+v ok=%v", binding, ok)
	}
}

func TestResponsesContinuationUsesBoundChannel(t *testing.T) {
	srvA, recA := newRecordingUpstream(t, "/v1/chat/completions", "reply-a")
	srvB, recB := newRecordingUpstream(t, "/v1/chat/completions", "reply-b")
	svc := newIntegrationGateway(t, writeResponsesConfig(t, srvA.URL, srvB.URL))

	svc.responseBindings.Put(responses.Binding{
		ResponseID: "resp_prev", ChannelID: "chan-b", UpstreamModel: "test-model", Model: "test-model",
	})
	rec := postResponses(t, svc, `{"model":"test-model","input":"continue","previous_response_id":"resp_prev"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if recA.count() != 0 || recB.count() != 1 {
		t.Fatalf("continuation must stick to chan-b: a=%d b=%d", recA.count(), recB.count())
	}
}

func TestResponsesContinuationModelMismatch(t *testing.T) {
	srvA, _ := newRecordingUpstream(t, "/v1/chat/completions", "reply")
	svc := newIntegrationGateway(t, writeResponsesConfig(t, srvA.URL, srvA.URL))

	svc.responseBindings.Put(responses.Binding{
		ResponseID: "resp_mm", ChannelID: "chan-a", UpstreamModel: "test-model", Model: "other-model",
	})
	rec := postResponses(t, svc, `{"model":"test-model","input":"continue","previous_response_id":"resp_mm"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestResponsesContinuationRouteUnavailable(t *testing.T) {
	srvA, _ := newRecordingUpstream(t, "/v1/chat/completions", "reply")
	svc := newIntegrationGateway(t, writeResponsesConfig(t, srvA.URL, srvA.URL))

	svc.responseBindings.Put(responses.Binding{
		ResponseID: "resp_gone", ChannelID: "missing-channel", UpstreamModel: "test-model", Model: "test-model",
	})
	rec := postResponses(t, svc, `{"model":"test-model","input":"continue","previous_response_id":"resp_gone"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestResponsesUnknownBindingFallsBackToRouting(t *testing.T) {
	srvA, recA := newRecordingUpstream(t, "/v1/chat/completions", "reply")
	svc := newIntegrationGateway(t, writeResponsesConfig(t, srvA.URL, srvA.URL))

	rec := postResponses(t, svc, `{"model":"test-model","input":"continue","previous_response_id":"resp_unknown"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if recA.count() != 1 {
		t.Fatalf("unknown binding should use normal routing, upstream calls=%d", recA.count())
	}
}

func TestBackgroundResponseJobLifecycle(t *testing.T) {
	srvA, _ := newRecordingUpstream(t, "/v1/chat/completions", "background-reply")
	disableResponseWorker(t)
	svc := newIntegrationGateway(t, writeResponsesConfig(t, srvA.URL, srvA.URL))

	rec := postResponses(t, svc, `{"model":"test-model","input":"do it later","background":true}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", rec.Code, rec.Body.String())
	}
	id := responseID(t, rec)

	if processed := svc.runResponseJobsOnce(); processed != 1 {
		t.Fatalf("expected one processed job, got %d", processed)
	}

	getReq := httptest.NewRequest(http.MethodGet, "/v1/responses/"+id, nil)
	getReq.Header.Set("Authorization", "Bearer "+integrationAccessToken)
	getRec := httptest.NewRecorder()
	svc.handleResponseByID(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", getRec.Code, getRec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(getRec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out["status"] != "completed" {
		t.Fatalf("expected completed status, got %v: %s", out["status"], getRec.Body.String())
	}
	if !strings.Contains(getRec.Body.String(), "background-reply") {
		t.Fatalf("result missing upstream content: %s", getRec.Body.String())
	}
}

func TestBackgroundResponseCancel(t *testing.T) {
	srvA, recA := newRecordingUpstream(t, "/v1/chat/completions", "should-not-run")
	disableResponseWorker(t)
	svc := newIntegrationGateway(t, writeResponsesConfig(t, srvA.URL, srvA.URL))

	rec := postResponses(t, svc, `{"model":"test-model","input":"cancel me","background":true}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", rec.Code)
	}
	id := responseID(t, rec)

	cancelReq := httptest.NewRequest(http.MethodPost, "/v1/responses/"+id+"/cancel", nil)
	cancelReq.Header.Set("Authorization", "Bearer "+integrationAccessToken)
	cancelRec := httptest.NewRecorder()
	svc.handleResponseByID(cancelRec, cancelReq)
	if cancelRec.Code != http.StatusOK {
		t.Fatalf("expected 200 cancel, got %d: %s", cancelRec.Code, cancelRec.Body.String())
	}
	if processed := svc.runResponseJobsOnce(); processed != 0 {
		t.Fatalf("cancelled job must not run, processed=%d", processed)
	}
	if recA.count() != 0 {
		t.Fatalf("cancelled job must not reach upstream")
	}
}
