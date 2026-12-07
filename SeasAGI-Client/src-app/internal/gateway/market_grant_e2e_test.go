package gateway

// F-3-1 / F-3-3 (client side): four-protocol forwarding and fail-closed after selecting a Token Market Grant.
//
// Covers the two rows in §4.2 "Frontend: after A subscribes and selects a Grant, fail closed on failure" and "Protocol":
//   - all four-protocol inbound requests are mapped to the corresponding /relay/* endpoint by source protocol, and carry X-Grant-Id;
//   - streaming responses are passed through to the caller verbatim;
//   - when the Relay returns an error, it fails closed by default (502 grant_relay_error) and never silently falls back to its own Key.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type marketRelayCapture struct {
	mu      sync.Mutex
	paths   []string
	grantID []string
	bodies  []string
}

func (c *marketRelayCapture) record(r *http.Request, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.paths = append(c.paths, r.URL.Path)
	c.grantID = append(c.grantID, r.Header.Get("X-Grant-Id"))
	c.bodies = append(c.bodies, string(body))
}

func (c *marketRelayCapture) last(t *testing.T) (string, string) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.paths) == 0 {
		t.Fatal("market relay received no requests")
	}
	return c.paths[len(c.paths)-1], c.grantID[len(c.grantID)-1]
}

func (c *marketRelayCapture) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.paths = nil
	c.grantID = nil
	c.bodies = nil
}

// newMarketRelay simulates the enterprise relay: returns preset responses by path prefix, uniformly failing when failStatus>0.
func newMarketRelay(t *testing.T, responses map[string]string, failStatus int) (*httptest.Server, *marketRelayCapture) {
	t.Helper()
	cap := &marketRelayCapture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		cap.record(r, raw)
		if failStatus > 0 {
			w.WriteHeader(failStatus)
			_, _ = io.WriteString(w, `{"error":"relay unavailable"}`)
			return
		}
		body, ok := matchRelayResponse(responses, r.URL.Path)
		if !ok {
			http.Error(w, "unexpected relay path: "+r.URL.Path, http.StatusNotFound)
			return
		}
		if strings.Contains(body, "data:") {
			w.Header().Set("Content-Type", "text/event-stream")
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, cap
}

func matchRelayResponse(responses map[string]string, path string) (string, bool) {
	for prefix, body := range responses {
		if strings.HasPrefix(path, prefix) {
			return body, true
		}
	}
	return "", false
}

func marketGrantConfig(t *testing.T, upstreamURL, relayURL string, fallback bool) string {
	t.Helper()
	return writeIntegrationConfig(t, upstreamURL, map[string]any{
		"rtk_enabled":              false,
		"caveman_enabled":          false,
		"selected_grant_id":        "grt_client_e2e",
		"selected_grant_relay_url": relayURL,
		"grant_fallback_to_byok":   fallback,
	})
}

func TestMarketGrantRoutesAllProtocols(t *testing.T) {
	relayResponses := map[string]string{
		"/relay/chat/completions": `{"id":"chatcmpl-relay","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"pong-chat"},"finish_reason":"stop"}]}`,
		"/relay/responses":        `{"id":"resp-relay","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"pong-responses"}]}]}`,
		"/relay/messages":         `{"id":"msg-relay","type":"message","role":"assistant","content":[{"type":"text","text":"pong-anthropic"}]}`,
		"/relay/gemini":           `{"candidates":[{"content":{"role":"model","parts":[{"text":"pong-gemini"}]}}]}`,
	}
	relaySrv, capture := newMarketRelay(t, relayResponses, 0)

	// Own-Key upstream: used to prove the request did not fall through to BYOK.
	upstream, byok := newRecordingUpstream(t, "/v1/chat/completions", "byok-should-not-be-used")
	svc := newIntegrationGateway(t, marketGrantConfig(t, upstream.URL, relaySrv.URL, false))

	cases := []struct {
		name          string
		path          string
		body          string
		wantRelayPath string
		wantMarker    string
		handler       func(*Service) http.HandlerFunc
	}{
		{
			name: "openai-chat", path: "/v1/chat/completions",
			body:          `{"model":"test-model","messages":[{"role":"user","content":"ping"}]}`,
			wantRelayPath: "/relay/chat/completions", wantMarker: "pong-chat",
			handler: func(s *Service) http.HandlerFunc { return s.handleChatCompletions },
		},
		{
			name: "openai-responses", path: "/v1/responses",
			body:          `{"model":"test-model","input":"ping"}`,
			wantRelayPath: "/relay/responses", wantMarker: "pong-responses",
			handler: func(s *Service) http.HandlerFunc { return s.handleResponses },
		},
		{
			name: "anthropic-messages", path: "/v1/messages",
			body:          `{"model":"test-model","max_tokens":32,"messages":[{"role":"user","content":"ping"}]}`,
			wantRelayPath: "/relay/messages", wantMarker: "pong-anthropic",
			handler: func(s *Service) http.HandlerFunc { return s.handleAnthropicMessages },
		},
		{
			name: "gemini", path: "/v1beta/models/test-model:generateContent",
			body:          `{"contents":[{"role":"user","parts":[{"text":"ping"}]}]}`,
			wantRelayPath: "/relay/gemini/v1beta/models/test-model:generateContent", wantMarker: "pong-gemini",
			handler: func(s *Service) http.HandlerFunc { return s.handleGemini },
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			capture.reset()
			resp := postProtocol(t, svc, tc.path, tc.body, tc.handler(svc))
			if resp.Code != http.StatusOK {
				t.Fatalf("gateway returned %d: %s", resp.Code, resp.Body.String())
			}
			if !strings.Contains(resp.Body.String(), tc.wantMarker) {
				t.Fatalf("response did not come from market relay: %s", resp.Body.String())
			}

			path, grantID := capture.last(t)
			if path != tc.wantRelayPath {
				t.Fatalf("relay path = %s, want %s", path, tc.wantRelayPath)
			}
			if grantID != "grt_client_e2e" {
				t.Fatalf("X-Grant-Id = %q, want grt_client_e2e", grantID)
			}
			if strings.Contains(strings.Join(capture.bodies, ""), "byok-should-not-be-used") {
				t.Fatal("market grant request must not reach BYOK upstream")
			}
			byok.mu.Lock()
			hits := len(byok.bodies)
			byok.mu.Unlock()
			if hits != 0 {
				t.Fatalf("BYOK upstream received %d requests while grant is selected", hits)
			}
		})
	}
}

func TestMarketGrantStreamingPassthrough(t *testing.T) {
	relayResponses := map[string]string{
		"/relay/chat/completions": "data: {\"id\":\"chatcmpl-relay\",\"choices\":[{\"delta\":{\"content\":\"pong-stream\"}}]}\n\ndata: [DONE]\n\n",
	}
	relaySrv, _ := newMarketRelay(t, relayResponses, 0)
	upstream, _ := newRecordingUpstream(t, "/v1/chat/completions", "byok-should-not-be-used")
	svc := newIntegrationGateway(t, marketGrantConfig(t, upstream.URL, relaySrv.URL, false))

	resp := postProtocol(t, svc, "/v1/chat/completions",
		`{"model":"test-model","stream":true,"messages":[{"role":"user","content":"ping"}]}`,
		svc.handleChatCompletions)
	if resp.Code != http.StatusOK {
		t.Fatalf("gateway returned %d: %s", resp.Code, resp.Body.String())
	}
	if !strings.Contains(strings.ToLower(resp.Header().Get("Content-Type")), "text/event-stream") {
		t.Fatalf("streaming content-type = %q", resp.Header().Get("Content-Type"))
	}
	if !strings.Contains(resp.Body.String(), "pong-stream") {
		t.Fatalf("streaming body was not passed through: %s", resp.Body.String())
	}
}

func TestMarketGrantFailureFailsClosed(t *testing.T) {
	relaySrv, capture := newMarketRelay(t, nil, http.StatusInternalServerError)
	upstream, byok := newRecordingUpstream(t, "/v1/chat/completions", "byok-should-not-be-used")
	svc := newIntegrationGateway(t, marketGrantConfig(t, upstream.URL, relaySrv.URL, false))

	resp := postProtocol(t, svc, "/v1/chat/completions",
		`{"model":"test-model","messages":[{"role":"user","content":"ping"}]}`,
		svc.handleChatCompletions)

	if resp.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 fail-closed, got %d: %s", resp.Code, resp.Body.String())
	}
	if !strings.Contains(resp.Body.String(), "BYOK fallback is disabled") {
		t.Fatalf("expected fail-closed error, got %s", resp.Body.String())
	}
	if paths, _ := capture.last(t); paths != "/relay/chat/completions" {
		t.Fatalf("relay was not called: %s", paths)
	}
	byok.mu.Lock()
	hits := len(byok.bodies)
	byok.mu.Unlock()
	if hits != 0 {
		t.Fatalf("fail-closed must not fall back to BYOK, got %d upstream hits", hits)
	}
}

// R1-1: the relay's 402 grant_exhausted must be passed through to the caller as-is, for the front end's renewal guidance.
func TestMarketGrantExhaustedPropagatesCode(t *testing.T) {
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = io.WriteString(w, `{"error":"subscription quota exhausted, please renew","code":"grant_exhausted"}`)
	}))
	t.Cleanup(relay.Close)
	upstream, _ := newRecordingUpstream(t, "/v1/chat/completions", "byok-should-not-be-used")
	svc := newIntegrationGateway(t, marketGrantConfig(t, upstream.URL, relay.URL, false))

	resp := postProtocol(t, svc, "/v1/chat/completions",
		`{"model":"test-model","messages":[{"role":"user","content":"ping"}]}`,
		svc.handleChatCompletions)

	if resp.Code != http.StatusPaymentRequired {
		t.Fatalf("expected 402 passthrough, got %d: %s", resp.Code, resp.Body.String())
	}
	if !strings.Contains(resp.Body.String(), `"grant_exhausted"`) {
		t.Fatalf("expected structured code in body, got %s", resp.Body.String())
	}
}
