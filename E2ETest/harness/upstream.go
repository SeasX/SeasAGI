package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// UpstreamCapture is a snapshot of one request received by the fake upstream, making the forwarding path, auth headers, and body assertable.
type UpstreamCapture struct {
	Method        string
	Path          string
	Authorization string
	Body          string
}

// FakeUpstream is the fake upstream built into E2E: it emulates an OpenAI-compatible service.
// It supports three response shapes — plain JSON, SSE streaming, and failure with a given status code — and records every request.
// Both the client and the community relay treat it as a real provider endpoint.
type FakeUpstream struct {
	Server *httptest.Server

	mu          sync.Mutex
	captures    []UpstreamCapture
	content     string
	failStatus  int
	delay       time.Duration
	abortStream bool
}

// NewFakeUpstream starts the fake upstream and registers test cleanup.
func NewFakeUpstream(t *testing.T) *FakeUpstream {
	t.Helper()
	u := &FakeUpstream{content: "pong-e2e"}
	u.Server = httptest.NewServer(http.HandlerFunc(u.handle))
	t.Cleanup(u.Server.Close)
	return u
}

// URL returns the fake upstream root address (no path).
func (u *FakeUpstream) URL() string { return u.Server.URL }

// SetContent sets the content marker used in plain and streaming responses.
func (u *FakeUpstream) SetContent(content string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.content = content
}

// SetFailStatus makes subsequent requests return the given status code (0 restores normal behavior).
func (u *FakeUpstream) SetFailStatus(code int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.failStatus = code
}

// SetDelay adds a fixed delay to subsequent requests, to verify rate limiting/concurrency semantics.
func (u *FakeUpstream) SetDelay(d time.Duration) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.delay = d
}

// SetStreamAbort makes streaming requests drop the connection before writing anything, simulating an upstream stream interruption.
func (u *FakeUpstream) SetStreamAbort(abort bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.abortStream = abort
}

// ChatCaptures returns all POST requests (excluding GET probes such as health checks),
// so it can assert "was the business request actually forwarded" without interference from background health checks.
func (u *FakeUpstream) ChatCaptures() []UpstreamCapture {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]UpstreamCapture, 0, len(u.captures))
	for _, c := range u.captures {
		if c.Method == http.MethodPost {
			out = append(out, c)
		}
	}
	return out
}

// ChatCount returns the number of POST business requests.
func (u *FakeUpstream) ChatCount() int {
	return len(u.ChatCaptures())
}

func (u *FakeUpstream) handle(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	u.captures = append(u.captures, UpstreamCapture{
		Method:        r.Method,
		Path:          r.URL.Path,
		Authorization: r.Header.Get("Authorization"),
		Body:          string(raw),
	})
	content, failStatus, delay, abortStream := u.content, u.failStatus, u.delay, u.abortStream
	u.mu.Unlock()

	if delay > 0 {
		time.Sleep(delay)
	}
	if failStatus > 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(failStatus)
		_, _ = io.WriteString(w, `{"error":"upstream failure"}`)
		return
	}

	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"gpt-4o-mini","object":"model"}]}`)
		return
	}

	var payload map[string]any
	_ = json.Unmarshal(raw, &payload)
	model, _ := payload["model"].(string)
	if model == "" {
		model = "gpt-4o-mini"
	}
	stream, _ := payload["stream"].(bool)

	if stream {
		if abortStream {
			// Simulates "the upstream returns 200 and closes immediately without writing a single byte":
			// this is the real trigger condition for the client's errStreamEndedBeforeContent (the first Read yields n==0).
			// The connection must not simply be dropped, or it would be treated as a network error rather than "stream ended before the first packet".
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		chunk := fmt.Sprintf(`{"id":"chatcmpl-e2e","object":"chat.completion.chunk","model":%q,"choices":[{"index":0,"delta":{"content":%q},"finish_reason":null}]}`+"\n\n", model, content)
		_, _ = io.WriteString(w, "data: "+chunk)
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl-e2e","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"id":"chatcmpl-e2e","object":"chat.completion","model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
		model, content)
}
