package semantic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func decisionServer(t *testing.T, id string, confidence float64, calls *int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls != nil {
			atomic.AddInt32(calls, 1)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		content := map[string]any{"candidate_id": id, "confidence": confidence}
		raw, _ := json.Marshal(content)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(raw)}}},
		})
	}))
}

func basePolicy(endpoint string) Policy {
	return Policy{
		Enabled:          true,
		Alias:            "auto",
		Endpoint:         endpoint,
		Model:            "router",
		MinConfidence:    0.5,
		DefaultCandidate: "cheap",
		Candidates: []Candidate{
			{ID: "cheap", Model: "gpt-4o-mini", Description: "fast and cheap"},
			{ID: "strong", Model: "gpt-4o", Description: "complex reasoning"},
		},
	}
}

func TestResolveAliasMismatchNotApplied(t *testing.T) {
	policy := basePolicy("http://127.0.0.1:1")
	_, applied := Resolve(context.Background(), policy, "gpt-4o", []map[string]any{{"role": "user", "content": "hi"}})
	if applied {
		t.Fatalf("non-alias model must not trigger semantic routing")
	}
}

func TestResolveChoosesCandidate(t *testing.T) {
	var calls int32
	srv := decisionServer(t, "strong", 0.92, &calls)
	defer srv.Close()
	policy := basePolicy(srv.URL)

	res, applied := Resolve(context.Background(), policy, "auto", []map[string]any{
		{"role": "system", "content": "SYSTEM_SECRET"},
		{"role": "user", "content": "old question"},
		{"role": "assistant", "content": "old answer"},
		{"role": "user", "content": "please solve this hard proof"},
	})
	if !applied {
		t.Fatalf("expected semantic routing to apply")
	}
	if res.Model != "gpt-4o" || res.CandidateID != "strong" || res.Fallback {
		t.Fatalf("unexpected resolution: %+v", res)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected one classifier call, got %d", calls)
	}
}

func TestResolveSendsOnlyLastUserText(t *testing.T) {
	var captured string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured = string(body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"candidate_id":"cheap","confidence":0.9}`}}},
		})
	}))
	defer srv.Close()

	policy := basePolicy(srv.URL)
	_, _ = Resolve(context.Background(), policy, "auto", []map[string]any{
		{"role": "system", "content": "SYSTEM_SECRET"},
		{"role": "user", "content": "HISTORY_SECRET"},
		{"role": "user", "content": "latest question"},
	})
	if strings.Contains(captured, "SYSTEM_SECRET") || strings.Contains(captured, "HISTORY_SECRET") {
		t.Fatalf("only the last user text may be sent: %s", captured)
	}
	if !strings.Contains(captured, "latest question") {
		t.Fatalf("last user text missing from classifier request: %s", captured)
	}
}

func TestResolveLowConfidenceFallsBack(t *testing.T) {
	srv := decisionServer(t, "strong", 0.2, nil)
	defer srv.Close()
	policy := basePolicy(srv.URL)

	res, applied := Resolve(context.Background(), policy, "auto", []map[string]any{{"role": "user", "content": "hello"}})
	if !applied {
		t.Fatalf("fallback should still apply with a default candidate")
	}
	if !res.Fallback || res.Model != "gpt-4o-mini" || res.Reason != "low_confidence" {
		t.Fatalf("unexpected fallback: %+v", res)
	}
}

func TestResolveTimeoutFallsBack(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	policy := basePolicy(srv.URL)
	policy.ClassifierTimeoutMS = 30

	res, applied := Resolve(context.Background(), policy, "auto", []map[string]any{{"role": "user", "content": "hello"}})
	if !applied || !res.Fallback || res.Model != "gpt-4o-mini" {
		t.Fatalf("timeout must fall back to default candidate: %+v", res)
	}
}

func TestResolveNoUserTextFallsBack(t *testing.T) {
	var calls int32
	srv := decisionServer(t, "strong", 0.99, &calls)
	defer srv.Close()
	policy := basePolicy(srv.URL)

	res, applied := Resolve(context.Background(), policy, "auto", []map[string]any{
		{"role": "system", "content": "system only"},
	})
	if !applied || !res.Fallback || res.Reason != "no_user_text" {
		t.Fatalf("missing user text must fall back: %+v", res)
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("no classifier call should happen without user text")
	}
}

func TestResolveOversizeFallsBackWithoutCall(t *testing.T) {
	var calls int32
	srv := decisionServer(t, "strong", 0.99, &calls)
	defer srv.Close()
	policy := basePolicy(srv.URL)
	policy.MaxInputBytes = 8

	res, applied := Resolve(context.Background(), policy, "auto", []map[string]any{
		{"role": "user", "content": strings.Repeat("x", 64)},
	})
	if !applied || !res.Fallback || res.Reason != "input_too_large" {
		t.Fatalf("oversize input must fall back: %+v", res)
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("oversize input must not call the classifier")
	}
}

func TestLastUserTextMultimodal(t *testing.T) {
	got := LastUserText([]map[string]any{
		{"role": "user", "content": []any{
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": "http://x"}},
			map[string]any{"type": "text", "text": "describe this"},
		}},
	})
	if got != "describe this" {
		t.Fatalf("expected text fragment, got %q", got)
	}
}

func TestAuditHasNoText(t *testing.T) {
	res := Resolution{Model: "gpt-4o", CandidateID: "strong", Confidence: 0.9, Fallback: false}
	audit := res.Audit("auto")
	if audit["event"] != "routing.semantic" || audit["alias"] != "auto" {
		t.Fatalf("unexpected audit: %+v", audit)
	}
	raw, _ := json.Marshal(audit)
	if strings.Contains(string(raw), "user text") {
		t.Fatalf("audit must not contain user text: %s", raw)
	}
}
