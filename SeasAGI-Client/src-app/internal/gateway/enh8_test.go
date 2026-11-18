package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEndpointsForModalities(t *testing.T) {
	cases := []struct {
		in   []string
		want []string
	}{
		{[]string{"chat"}, []string{"/v1/chat/completions", "/v1/messages", "/v1/responses", "/v1beta"}},
		{[]string{"embeddings"}, []string{"/v1/embeddings"}},
		{[]string{"rerank"}, []string{"/v1/rerank"}},
		{[]string{"image", "tts"}, []string{"/v1/images/generations", "/v1/audio/speech"}},
	}
	for _, c := range cases {
		got := endpointsForModalities(c.in)
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Fatalf("endpointsForModalities(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestEstimateRerankTokens(t *testing.T) {
	payload := map[string]any{
		"query":     "hello world",                                         // 11 chars
		"documents": []any{"12345678", map[string]any{"text": "abcdefgh"}}, // 16 chars
	}
	// 27 chars / 4 = 6
	if got := estimateRerankTokens(payload); got != 6 {
		t.Fatalf("estimateRerankTokens = %d, want 6", got)
	}
}

func TestParseBatchItemsRequests(t *testing.T) {
	body := []byte(`{"requests":[{"custom_id":"a","url":"/v1/chat/completions","body":{"model":"gpt-4o"}}]}`)
	items, err := parseBatchItems(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].CustomID != "a" {
		t.Fatalf("unexpected items: %+v", items)
	}
}

func TestParseBatchItemsJSONL(t *testing.T) {
	body := []byte(`{"input":"{\"custom_id\":\"a\",\"body\":{\"model\":\"m\"}}\n{\"custom_id\":\"b\",\"body\":{\"model\":\"m\"}}"}`)
	items, err := parseBatchItems(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].CustomID != "a" || items[1].CustomID != "b" {
		t.Fatalf("unexpected items: %+v", items)
	}
}

func TestBatchSupportedEndpoints(t *testing.T) {
	for _, ep := range []string{"/v1/chat/completions", "/v1/rerank", "/v1/embeddings"} {
		if !isBatchSupportedEndpoint(ep) {
			t.Fatalf("expected %s supported", ep)
		}
	}
	if isBatchSupportedEndpoint("/v1/images/generations") {
		t.Fatal("images should not be supported in batch mode")
	}
}

func TestWriteUnsupportedEndpointCode(t *testing.T) {
	w := httptest.NewRecorder()
	writeUnsupportedEndpoint(w, "/v1/videos")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
	var resp struct {
		Error struct {
			Code     string `json:"code"`
			Endpoint string `json:"endpoint"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error.Code != "unsupported_endpoint" || resp.Error.Endpoint != "/v1/videos" {
		t.Fatalf("unexpected error body: %+v", resp)
	}
}

func TestBatchManagerLifecycle(t *testing.T) {
	m := newBatchManager()
	job := &batchJob{ID: "b1", Status: batchStatusInProgress, Total: 1}
	m.put(job)
	if got, ok := m.get("b1"); !ok || got.ID != "b1" {
		t.Fatal("expected job to be retrievable")
	}
	if len(m.list()) != 1 {
		t.Fatal("expected 1 job in list")
	}
	if !m.delete("b1") {
		t.Fatal("expected delete to succeed")
	}
	if _, ok := m.get("b1"); ok {
		t.Fatal("job should be deleted")
	}
}
