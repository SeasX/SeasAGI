package security

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func classifierServer(t *testing.T, score float64, categories []string, status int, calls *int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls != nil {
			atomic.AddInt32(calls, 1)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		if status >= 400 {
			w.WriteHeader(status)
			return
		}
		content, _ := json.Marshal(map[string]any{"score": score, "categories": categories})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(content)}}},
		})
	}))
}

func TestModelGuardrailBlocksAboveThreshold(t *testing.T) {
	var calls int32
	srv := classifierServer(t, 0.95, []string{"violence"}, 200, &calls)
	defer srv.Close()

	g := NewModelGuardrail(ModelGuardrailConfig{Enabled: true, Endpoint: srv.URL, Model: "guard", Threshold: 0.7})
	res := g.Run(&Input{Messages: []map[string]any{{"role": "user", "content": "harmful text"}}}, ModeBlock)
	if len(res.Findings) != 1 || res.Findings[0].Rule != ModelGuardrailName+":violence" {
		t.Fatalf("unexpected findings: %+v", res.Findings)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected one classifier call, got %d", calls)
	}
}

func TestModelGuardrailPassesBelowThreshold(t *testing.T) {
	srv := classifierServer(t, 0.1, nil, 200, nil)
	defer srv.Close()

	g := NewModelGuardrail(ModelGuardrailConfig{Enabled: true, Endpoint: srv.URL, Model: "guard"})
	res := g.Run(&Input{Messages: []map[string]any{{"role": "user", "content": "hello"}}}, ModeBlock)
	if len(res.Findings) != 0 {
		t.Fatalf("expected no findings, got %+v", res.Findings)
	}
}

func TestModelGuardrailFailClosedOnError(t *testing.T) {
	srv := classifierServer(t, 0, nil, http.StatusInternalServerError, nil)
	defer srv.Close()

	g := NewModelGuardrail(ModelGuardrailConfig{
		Enabled: true, Endpoint: srv.URL, Model: "guard", OnUnavailable: ModelFailClosed,
	})
	res := g.Run(&Input{Messages: []map[string]any{{"role": "user", "content": "hello"}}}, ModeWarn)
	if len(res.Findings) != 1 || !res.Findings[0].ForceBlock {
		t.Fatalf("fail_closed must force block: %+v", res.Findings)
	}
	if res.Findings[0].Rule != ModelGuardrailName+":detector_unavailable" {
		t.Fatalf("unexpected rule: %s", res.Findings[0].Rule)
	}
}

func TestModelGuardrailAllowWithAudit(t *testing.T) {
	srv := classifierServer(t, 0, nil, http.StatusBadGateway, nil)
	defer srv.Close()

	g := NewModelGuardrail(ModelGuardrailConfig{
		Enabled: true, Endpoint: srv.URL, Model: "guard", OnUnavailable: ModelAllowWithAudit,
	})
	res := g.Run(&Input{Messages: []map[string]any{{"role": "user", "content": "hello"}}}, ModeBlock)
	if res.Action != ModeWarn {
		t.Fatalf("allow_with_audit must degrade to warn, got %s", res.Action)
	}
	if len(res.Findings) != 1 || res.Findings[0].ForceBlock {
		t.Fatalf("allow_with_audit must not force block: %+v", res.Findings)
	}
}

func TestModelGuardrailWorkBudget(t *testing.T) {
	var calls int32
	srv := classifierServer(t, 0.99, nil, 200, &calls)
	defer srv.Close()

	g := NewModelGuardrail(ModelGuardrailConfig{
		Enabled: true, Endpoint: srv.URL, Model: "guard", MaxBytes: 32, MaxChunks: 2,
	})
	res := g.Run(&Input{Messages: []map[string]any{{"role": "user", "content": strings.Repeat("a", 128)}}}, ModeBlock)
	if len(res.Findings) != 1 || res.Findings[0].Rule != ModelGuardrailName+":work_budget_exceeded" {
		t.Fatalf("unexpected findings: %+v", res.Findings)
	}
	if !res.Findings[0].ForceBlock {
		t.Fatalf("work budget exceeded must force block")
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("work budget must be checked before any network call, got %d calls", calls)
	}
}

func TestModelGuardrailSkipsSystemPrompt(t *testing.T) {
	var captured string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured = string(body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"score":0.1}`}}},
		})
	}))
	defer srv.Close()

	g := NewModelGuardrail(ModelGuardrailConfig{Enabled: true, Endpoint: srv.URL, Model: "guard"})
	_ = g.Run(&Input{Messages: []map[string]any{
		{"role": "system", "content": "SYSTEM_SECRET"},
		{"role": "user", "content": "user text"},
	}}, ModeBlock)
	if strings.Contains(captured, "SYSTEM_SECRET") {
		t.Fatalf("system prompt must not be sent to the classifier: %s", captured)
	}
	if !strings.Contains(captured, "user text") {
		t.Fatalf("user text should be sent to the classifier: %s", captured)
	}
}

func TestModelGuardrailDisabledNoCall(t *testing.T) {
	var calls int32
	srv := classifierServer(t, 0.99, nil, 200, &calls)
	defer srv.Close()

	g := NewModelGuardrail(ModelGuardrailConfig{Enabled: false, Endpoint: srv.URL, Model: "guard"})
	res := g.Run(&Input{Messages: []map[string]any{{"role": "user", "content": "hello"}}}, ModeBlock)
	if res.Action != ModeOff || len(res.Findings) != 0 {
		t.Fatalf("disabled guardrail must be a no-op: %+v", res)
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("disabled guardrail must not call the endpoint")
	}
}

// The engine must let ForceBlock override the warn policy, ensuring fail-closed cannot be downgraded.
func TestEngineForceBlockOverridesWarn(t *testing.T) {
	engine := NewEngine()
	engine.Register(&forceBlockGuardrail{})
	engine.SetPolicy("force_block", ModeWarn)
	res := engine.Run(StagePreCall, &Input{Messages: []map[string]any{{"role": "user", "content": "x"}}})
	if res.Action != ModeBlock {
		t.Fatalf("ForceBlock finding must make the engine block, got %s", res.Action)
	}
}

type forceBlockGuardrail struct{}

func (g *forceBlockGuardrail) Name() string { return "force_block" }
func (g *forceBlockGuardrail) Hook() string { return "model" }
func (g *forceBlockGuardrail) Run(in *Input, mode Mode) Result {
	return Result{Action: mode, Findings: []Finding{{Rule: "force_block:unavailable", Severity: "high", Count: 1, ForceBlock: true}}}
}
