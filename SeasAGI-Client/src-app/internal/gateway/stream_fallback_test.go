package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPeekStreamStartRejectsEmptyBody(t *testing.T) {
	body := io.NopCloser(strings.NewReader(""))
	if _, err := peekStreamStart(body); err == nil {
		t.Fatal("empty stream must be treated as a failure before first content")
	}
}

func TestPeekStreamStartReplaysFirstChunk(t *testing.T) {
	const payload = "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"
	body := io.NopCloser(strings.NewReader(payload + "data: [DONE]\n\n"))
	probed, err := peekStreamStart(body)
	if err != nil {
		t.Fatalf("probe failed: %v", err)
	}
	raw, err := io.ReadAll(probed)
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if string(raw) != payload+"data: [DONE]\n\n" {
		t.Fatalf("replayed body mismatch:\n%s", string(raw))
	}
}

// ENH-10: the first candidate returns 200 with no body, so the request must fall through to the
// second candidate instead of surfacing an empty stream to the caller.
func TestStreamFallsBackBeforeFirstContent(t *testing.T) {
	var badHits, goodHits atomic.Int32

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		badHits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		// Return without writing any event: the client sees an empty stream.
	}))
	defer bad.Close()

	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		goodHits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"id\":\"e2e\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello-from-backup\"},\"finish_reason\":null}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"id\":\"e2e\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer good.Close()

	cfg := map[string]any{
		"default_model":      "enh10-combo",
		"default_combo_name": "enh10-combo",
		"routing_strategy":   "fallback",
		"model_combos": []map[string]any{{
			"name":     "enh10-combo",
			"strategy": "fallback",
			"steps": []map[string]any{
				{"channel_id": "ch_bad_stream", "model": "test-model"},
				{"channel_id": "ch_good_stream", "model": "test-model"},
			},
		}},
	}
	state := map[string]any{
		"config": cfg,
		"channels": []map[string]any{
			{
				"channel_id":    "ch_bad_stream",
				"channel_type":  "byok",
				"provider_type": "openai",
				"display_name":  "Bad Stream",
				"base_url":      bad.URL,
				"enabled":       true,
				"health_status": "healthy",
				"weight":        1,
			},
			{
				"channel_id":    "ch_good_stream",
				"channel_type":  "byok",
				"provider_type": "openai",
				"display_name":  "Good Stream",
				"base_url":      good.URL,
				"enabled":       true,
				"health_status": "healthy",
				"weight":        1,
			},
		},
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	svc := newIntegrationGateway(t, path)
	rec := postChat(t, svc, `{"model":"enh10-combo","stream":true,"messages":[{"role":"user","content":"ping"}]}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 after fallback, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "hello-from-backup") {
		t.Fatalf("expected backup stream content, got: %s", body)
	}
	if badHits.Load() != 1 {
		t.Fatalf("bad upstream hits = %d, want 1", badHits.Load())
	}
	if goodHits.Load() != 1 {
		t.Fatalf("good upstream hits = %d, want 1", goodHits.Load())
	}
}
