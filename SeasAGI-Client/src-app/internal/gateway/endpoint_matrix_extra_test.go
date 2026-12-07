package gateway

// endpoint_matrix.go supplemental tests: covers path normalization, sub-resource prefix parsing, and pass-through for non-inference paths.

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeEndpointPathVariants(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"  /v1/chat/completions/  ", "/v1/chat/completions"},
		{"/v1/responses?stream=1#frag", "/v1/responses"},
		{"/v1//", "/v1"},
		{"/", "/"},
		{"", ""},
		{"?q=1", ""},
	}
	for _, tc := range cases {
		if got := normalizeEndpointPath(tc.in); got != tc.want {
			t.Errorf("normalizeEndpointPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestLookupEndpointCapabilitySubResources(t *testing.T) {
	cap, ok := lookupEndpointCapability("/v1/videos/abc/status")
	if !ok {
		t.Fatal("videos sub-resource must be registered")
	}
	if cap.Supported {
		t.Fatal("videos sub-resource must stay unsupported")
	}

	cap, ok = lookupEndpointCapability("/v1beta/models/gemini-pro:generateContent")
	if !ok || !cap.AllowChat {
		t.Fatalf("v1beta prefix must resolve to chat capability: %+v ok=%v", cap, ok)
	}

	if _, ok := lookupEndpointCapability("/v2/anything"); ok {
		t.Fatal("unknown prefix must not resolve")
	}
}

func TestEndpointCapabilityGatePassesNonInferencePaths(t *testing.T) {
	called := 0
	gate := endpointCapabilityGate(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called++
		w.WriteHeader(http.StatusOK)
	}))

	for _, path := range []string{"/health", "/v1/models/", "/node/tunnel", "/"} {
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", path, rec.Code)
		}
	}
	if called != 4 {
		t.Fatalf("next handler called %d times, want 4", called)
	}
}
