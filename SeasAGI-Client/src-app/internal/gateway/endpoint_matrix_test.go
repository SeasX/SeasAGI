package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEndpointCapabilitiesMatrix(t *testing.T) {
	cases := []struct {
		path                       string
		chat, toolCall, mcp, write bool
	}{
		{"/v1/chat/completions", true, true, true, false},
		{"/v1/responses", true, true, true, false},
		{"/v1/embeddings", true, false, false, false},
		{"/v1/rerank", true, false, false, false},
		{"/v1/images/generations", false, false, false, true},
		{"/v1/audio/speech", false, false, false, true},
		{"/v1/audio/transcriptions", false, false, false, true},
		{"/v1/batches", true, false, false, true},
		{"/v1/realtime", true, true, true, false},
	}
	for _, tc := range cases {
		cap, ok := EndpointCapabilities("POST", tc.path)
		if !ok {
			t.Fatalf("%s: expected registered endpoint, got ok=false", tc.path)
		}
		if !cap.Supported {
			t.Fatalf("%s: expected Supported=true", tc.path)
		}
		if cap.AllowChat != tc.chat {
			t.Fatalf("%s: AllowChat=%v want %v", tc.path, cap.AllowChat, tc.chat)
		}
		if cap.AllowToolCall != tc.toolCall {
			t.Fatalf("%s: AllowToolCall=%v want %v", tc.path, cap.AllowToolCall, tc.toolCall)
		}
		if cap.AllowMCP != tc.mcp {
			t.Fatalf("%s: AllowMCP=%v want %v", tc.path, cap.AllowMCP, tc.mcp)
		}
		if cap.AllowWriteOperation != tc.write {
			t.Fatalf("%s: AllowWriteOperation=%v want %v", tc.path, cap.AllowWriteOperation, tc.write)
		}
	}
}

func TestEndpointCapabilitiesUnknownPath(t *testing.T) {
	for _, path := range []string{"/v1/unknown", "/v1/chat", "", "/"} {
		if _, ok := EndpointCapabilities("POST", path); ok {
			t.Fatalf("%s: unknown endpoint must not be allowed", path)
		}
	}
	if _, ok := EndpointCapabilities("BREW", "/v1/chat/completions"); ok {
		t.Fatal("unsupported HTTP method must not be allowed")
	}
}

func TestEndpointCapabilitiesVideosNotDelivered(t *testing.T) {
	for _, path := range []string{"/v1/videos", "/v1/videos/generations"} {
		cap, ok := EndpointCapabilities("POST", path)
		if ok {
			t.Fatalf("%s: not-delivered endpoint must return ok=false", path)
		}
		if cap.Supported {
			t.Fatalf("%s: expected Supported=false", path)
		}
	}
}

func TestEndpointCapabilitiesChatEndpointsNotWrite(t *testing.T) {
	for _, path := range []string{"/v1/chat/completions", "/v1/responses"} {
		cap, ok := EndpointCapabilities("POST", path)
		if !ok {
			t.Fatalf("%s: expected registered endpoint", path)
		}
		if cap.AllowWriteOperation {
			t.Fatalf("%s: chat endpoint must not allow write operations", path)
		}
		if !cap.AllowChat || !cap.AllowToolCall {
			t.Fatalf("%s: chat endpoint must allow chat + tool calls", path)
		}
	}
}

func TestEndpointCapabilitiesImagesNoChatButWrite(t *testing.T) {
	cap, ok := EndpointCapabilities("POST", "/v1/images/generations")
	if !ok {
		t.Fatal("images/generations should be registered")
	}
	if cap.AllowChat {
		t.Fatal("images/generations must not allow chat")
	}
	if !cap.AllowWriteOperation {
		t.Fatal("images/generations must allow write operations")
	}
}

// MAG-7: gateway routes served through prefixes resolve to their parent capability.
func TestEndpointCapabilitiesPrefixRoutes(t *testing.T) {
	if _, ok := EndpointCapabilities("GET", "/v1/batches/batch_123"); !ok {
		t.Fatal("batch sub-route must be registered")
	}
	if _, ok := EndpointCapabilities("POST", "/v1beta/models/gemini-pro:generateContent"); !ok {
		t.Fatal("v1beta Gemini route must be registered")
	}
}

// MAG-7: the capability gate rejects undelivered and unregistered inference
// endpoints while leaving known routes and /v1/models untouched.
func TestEndpointCapabilityGate(t *testing.T) {
	next := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }
	gate := endpointCapabilityGate(http.HandlerFunc(next))

	cases := []struct {
		method, path string
		want         int
	}{
		{"POST", "/v1/videos", http.StatusNotImplemented},
		{"POST", "/v1/videos/generations", http.StatusNotImplemented},
		{"POST", "/v1/unknown", http.StatusNotFound},
		{"POST", "/v1", http.StatusNotFound},
		{"POST", "/v1/chat/completions", http.StatusOK},
		{"POST", "/v1/messages", http.StatusOK},
		{"POST", "/v1/responses", http.StatusOK},
		{"POST", "/v1/images/generations", http.StatusOK},
		{"POST", "/v1/batches", http.StatusOK},
		{"GET", "/v1/batches/batch_123", http.StatusOK},
		{"POST", "/v1beta/models/gemini-pro:generateContent", http.StatusOK},
		{"GET", "/v1/models", http.StatusOK},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s %s: status = %d, want %d", tc.method, tc.path, rec.Code, tc.want)
		}
	}
}

// MAG-7: native passthrough is off by default and requests asking for it are
// rejected with an explicit error.
func TestNativePassthroughDisabledByDefault(t *testing.T) {
	svc := &Service{}
	if svc.NativePassthroughEnabled() {
		t.Fatal("native passthrough must default to disabled")
	}
	gate := svc.nativePassthroughGate(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	req.Header.Set(HeaderNativePassthrough, "1")
	rec := httptest.NewRecorder()
	gate.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("native passthrough must be rejected when disabled, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "native passthrough is disabled") {
		t.Fatalf("expected explicit error message, got %s", rec.Body.String())
	}

	// A normal request without the marker is untouched.
	plain := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	plainRec := httptest.NewRecorder()
	gate.ServeHTTP(plainRec, plain)
	if plainRec.Code != http.StatusOK {
		t.Fatalf("plain request must pass, got %d", plainRec.Code)
	}
}

// MAG-7: enabling the switch allows native passthrough requests.
func TestNativePassthroughEnabledAllowsRequest(t *testing.T) {
	svc := &Service{}
	svc.SetNativePassthroughEnabled(true)
	gate := svc.nativePassthroughGate(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	req.Header.Set(HeaderNativePassthrough, "true")
	rec := httptest.NewRecorder()
	gate.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("native passthrough should be allowed when enabled, got %d", rec.Code)
	}
}
