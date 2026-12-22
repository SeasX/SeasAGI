package gateway

// PX-15 (2026-12-20): inbound loop gate tests. A request whose
// hop header lists this process's instance id is rejected on
// inference paths; foreign ids, missing headers, and
// non-inference paths pass through.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

func loopGateProbe(t *testing.T, path, hopHeader string) (int, string) {
	t.Helper()
	reached := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	})
	req := httptest.NewRequest(http.MethodPost, path, nil)
	if hopHeader != "" {
		req.Header.Set(providers.HopHeader, hopHeader)
	}
	rec := httptest.NewRecorder()
	hopLoopGate(next).ServeHTTP(rec, req)
	if reached {
		return http.StatusOK, ""
	}
	return rec.Code, rec.Body.String()
}

func TestHopLoopGateRejectsOwnInstance(t *testing.T) {
	code, body := loopGateProbe(t, "/v1/chat/completions", providers.GatewayInstanceID())
	if code != http.StatusBadRequest {
		t.Fatalf("own-instance inference request: status = %d, want 400", code)
	}
	if !strings.Contains(body, "gateway_loop") {
		t.Fatalf("rejection body should name the loop: %s", body)
	}
	code, _ = loopGateProbe(t, "/v1beta/models/gemini:generateContent", "other, "+providers.GatewayInstanceID())
	if code != http.StatusBadRequest {
		t.Fatalf("own id mid-chain on /v1beta: status = %d, want 400", code)
	}
}

func TestHopLoopGatePassesLegitimateTraffic(t *testing.T) {
	for _, tc := range []struct{ path, hop string }{
		{"/v1/chat/completions", ""},
		{"/v1/chat/completions", "another-instance"},
		{"/v1/models", "another-instance"},
		{"/health", providers.GatewayInstanceID()},
		{"/", providers.GatewayInstanceID()},
		{"/node/v1/chat/completions", providers.GatewayInstanceID()},
	} {
		if code, _ := loopGateProbe(t, tc.path, tc.hop); code != http.StatusOK {
			t.Errorf("path %q hop %q: status = %d, want pass-through", tc.path, tc.hop, code)
		}
	}
}
