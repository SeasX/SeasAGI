package relay

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

// The JSON entry point must return 413 when the limit is exceeded and must not read unbounded data into memory.
func TestReadJSONBodyRejectsOversizedBody(t *testing.T) {
	oldLimit := maxJSONBodyBytes
	maxJSONBodyBytes = 16
	defer func() { maxJSONBodyBytes = oldLimit }()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/relay/chat/completions", strings.NewReader(strings.Repeat("a", 64)))

	if _, ok := readJSONBody(c); ok {
		t.Fatal("expected oversized body to be rejected")
	}
	if w.Code != 413 {
		t.Fatalf("status = %d, want 413", w.Code)
	}
}

// The multipart entry point is subject to the same size limit.
func TestReadMultipartFormRejectsOversizedBody(t *testing.T) {
	oldLimit := maxMultipartBodyBytes
	maxMultipartBodyBytes = 64
	defer func() { maxMultipartBodyBytes = oldLimit }()

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("model", "whisper-1")
	_ = writer.WriteField("padding", strings.Repeat("x", 256))
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest("POST", "/relay/audio/transcriptions", &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req

	if _, ok := readMultipartForm(c); ok {
		t.Fatal("expected oversized multipart body to be rejected")
	}
	if w.Code != 413 {
		t.Fatalf("status = %d, want 413", w.Code)
	}
}

// A valid multipart request should be parseable.
func TestReadMultipartFormAcceptsValidBody(t *testing.T) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("model", "whisper-1")
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest("POST", "/relay/audio/transcriptions", &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req

	form, ok := readMultipartForm(c)
	if !ok {
		t.Fatalf("expected multipart form to parse, status=%d", w.Code)
	}
	if got := form.Value["model"]; len(got) != 1 || got[0] != "whisper-1" {
		t.Fatalf("unexpected form values: %+v", form.Value)
	}
}

// Streaming forwarding must write and flush frame by frame to avoid first-token latency.
func TestCopyStreamWritesAndFlushes(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	payload := "data: {\"delta\":\"hi\"}\n\ndata: [DONE]\n\n"
	copyStream(c, strings.NewReader(payload))

	if w.Body.String() != payload {
		t.Fatalf("stream body = %q, want %q", w.Body.String(), payload)
	}
	if !w.Flushed {
		t.Fatal("expected stream to be flushed")
	}
}

// Streaming responses should not have an overall timeout covering the whole body; only the response header wait time is limited.
func TestUpstreamClientHasNoOverallTimeout(t *testing.T) {
	if upstreamClient.Timeout != 0 {
		t.Fatalf("upstreamClient.Timeout = %v, want 0 (only header timeout)", upstreamClient.Timeout)
	}
	transport, ok := upstreamClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected transport type %T", upstreamClient.Transport)
	}
	if transport.ResponseHeaderTimeout == 0 {
		t.Fatal("expected ResponseHeaderTimeout to be set")
	}
}
