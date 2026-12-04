package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

func semanticClassifier(t *testing.T, candidateID string, confidence float64) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		content, _ := json.Marshal(map[string]any{"candidate_id": candidateID, "confidence": confidence})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(content)}}},
		})
	}))
}

func semanticPolicy(endpoint string) *config.SemanticRoutingConfig {
	return &config.SemanticRoutingConfig{
		Enabled:             true,
		Alias:               "auto",
		Endpoint:            endpoint,
		Model:               "router",
		ClassifierTimeoutMS: 1000,
		MinConfidence:       0.5,
		DefaultCandidate:    "cheap",
		Candidates: []config.SemanticCandidate{
			{ID: "cheap", Model: "gpt-4o-mini"},
			{ID: "strong", Model: "gpt-4o"},
		},
	}
}

func TestResolveSemanticModelApplies(t *testing.T) {
	srv := semanticClassifier(t, "strong", 0.93)
	defer srv.Close()
	svc := &Service{}

	res, applied := svc.resolveSemanticModel(context.Background(), semanticPolicy(srv.URL), "auto",
		[]map[string]any{{"role": "user", "content": "hard proof"}})
	if !applied || res.Model != "gpt-4o" {
		t.Fatalf("expected semantic resolution to gpt-4o, got %+v applied=%v", res, applied)
	}
}

func TestResolveSemanticModelDisabledOrAliasMismatch(t *testing.T) {
	srv := semanticClassifier(t, "strong", 0.93)
	defer srv.Close()
	svc := &Service{}

	disabled := semanticPolicy(srv.URL)
	disabled.Enabled = false
	if _, applied := svc.resolveSemanticModel(context.Background(), disabled, "auto", []map[string]any{{"role": "user", "content": "x"}}); applied {
		t.Fatalf("disabled policy must not apply")
	}

	policy := semanticPolicy(srv.URL)
	if _, applied := svc.resolveSemanticModel(context.Background(), policy, "gpt-4o", []map[string]any{{"role": "user", "content": "x"}}); applied {
		t.Fatalf("non-alias model must not apply")
	}
}

func TestResolveSemanticModelNilPolicy(t *testing.T) {
	svc := &Service{}
	if _, applied := svc.resolveSemanticModel(context.Background(), nil, "auto", nil); applied {
		t.Fatalf("nil policy must not apply")
	}
}
