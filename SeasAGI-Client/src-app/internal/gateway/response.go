package gateway

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
)

func (s *Service) validateToken(r *http.Request) bool {
	auth := r.Header.Get("Authorization")
	if len(auth) <= 7 || !strings.HasPrefix(auth, "Bearer ") {
		return false
	}
	return s.tokenMatches(strings.TrimSpace(auth[7:]))
}

// tokenMatches compares access tokens in constant time; shared by the HTTP and WebSocket entry points.
func (s *Service) tokenMatches(token string) bool {
	if token == "" {
		return false
	}
	s.mu.RLock()
	currentToken := s.accessToken
	s.mu.RUnlock()
	return subtle.ConstantTimeCompare([]byte(token), []byte(currentToken)) == 1
}

// ServeGatewayRequest reuses the HTTP main chain to process a request in-process and returns (status code, response body).
// The WebSocket bridge uses it to reuse exactly the same auth / rate limiting / DLP / routing / forwarding / accounting logic as HTTP,
// preventing WebSocket from becoming a side channel that bypasses governance.
func (s *Service) ServeGatewayRequest(path string, body []byte, token string) (int, []byte) {
	req, err := http.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return http.StatusBadRequest, []byte(`{"error":{"message":"invalid ws request"}}`)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	rec := &bodyRecorder{header: make(http.Header)}
	switch path {
	case "/v1/chat/completions":
		s.handleChatCompletions(rec, req)
	case "/v1/responses":
		s.handleResponses(rec, req)
	case "/v1/models":
		s.handleListModels(rec, req)
	case "/v1/rerank":
		s.handleRerank(rec, req)
	case "/v1/embeddings":
		s.handleEmbeddings(rec, req)
	case "/v1/images/generations":
		s.handleImageGenerations(rec, req)
	default:
		return http.StatusNotFound, []byte(`{"error":{"message":"unsupported websocket message type"}}`)
	}
	return rec.snapshot()
}

// bodyRecorder collects the handler's response in memory so the result can be retrieved when reusing the HTTP chain in-process.
type bodyRecorder struct {
	header http.Header
	status int
	buf    bytes.Buffer
}

func (r *bodyRecorder) Header() http.Header { return r.header }

func (r *bodyRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

func (r *bodyRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.buf.Write(p)
}

// Flush makes bodyRecorder satisfy http.Flusher (streaming handlers call it); here it only accumulates without sending in real time.
func (r *bodyRecorder) Flush() {}

func (r *bodyRecorder) snapshot() (int, []byte) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.status, r.buf.Bytes()
}

// releaseOnCloseBody returns the channel's concurrency slot when the response body is closed (stream ends). For streaming
// requests the Body stays alive until the client finishes reading, so the slot stays occupied too, making MaxConcurrent truly effective for streaming (CL-15).
type releaseOnCloseBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (b *releaseOnCloseBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.release)
	return err
}

func copyHeaders(dst, src http.Header) {
	for key, values := range src {
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

// readLimitedBody reads a request body with a size limit; returns 413 and ok=false when exceeded (CL-13).
func readLimitedBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "Request body too large")
			return nil, false
		}
		writeJSONError(w, http.StatusBadRequest, "Failed to read request body")
		return nil, false
	}
	return body, true
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    "invalid_request_error",
			"code":    status,
		},
	})
}

// writeJSONErrorCode writes a JSON error with a structured error code (e.g. grant_exhausted / grant_expired),
// so the front end can tell "quota exhausted" / "subscription expired" apart and offer renewal guidance (R1-1).
func writeJSONErrorCode(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    "invalid_request_error",
			"code":    code,
		},
	})
}

// writeGrantRelayFailure writes a relay failure back to the client and returns the written code/message for logging.
// Structured error codes from the relay such as grant_exhausted / grant_expired are passed through as-is (R1-1).
func writeGrantRelayFailure(w http.ResponseWriter, gerr error, prefix string) (*string, *string) {
	code := "grant_relay_error"
	status := http.StatusBadGateway
	detail := "token market relay request failed"
	if gerr != nil {
		detail = gerr.Error()
	}
	var relErr *grantRelayError
	if errors.As(gerr, &relErr) {
		code = relErr.Code
		// 4xx (quota exhausted/expired, etc.) is passed through as-is; the relay's own 5xx is uniformly returned as 502 (upstream fault, not a caller error).
		if relErr.StatusCode >= 400 && relErr.StatusCode < 500 {
			status = relErr.StatusCode
		}
		detail = relErr.Message
	}
	message := prefix + ": " + detail
	writeJSONErrorCode(w, status, code, message)
	return &code, &message
}
