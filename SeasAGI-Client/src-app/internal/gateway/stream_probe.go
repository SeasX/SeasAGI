package gateway

import (
	"errors"
	"io"

	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// streamProbeBufferSize is the read size for the first stream chunk. It is large enough to hold
// typical first SSE frames (role delta, usage-only chunks) without splitting them.
const streamProbeBufferSize = 32 * 1024

// errStreamEndedBeforeContent marks a stream that closed before producing a single byte.
var errStreamEndedBeforeContent = errors.New("stream ended before first content")

// peekStreamStart reads the first chunk of an SSE body before the response is handed to the caller.
//
// The gateway uses this to implement LiteLLM-style "retry before first content": if the provider
// returns 200 and then closes or errors without writing anything, the step counts as a retryable
// failure so the router can fall back to the next candidate. Once any byte arrives the body is
// replayed unchanged, so callers observe exactly what the provider sent.
//
// Reading the first chunk does not add latency in the normal case: the gateway was going to wait
// for that byte anyway before writing anything downstream.
func peekStreamStart(body io.ReadCloser) (io.ReadCloser, error) {
	if body == nil {
		return nil, errStreamEndedBeforeContent
	}
	buffer := make([]byte, streamProbeBufferSize)
	n, err := body.Read(buffer)
	if n == 0 {
		_ = body.Close()
		if err != nil {
			return nil, errStreamEndedBeforeContent
		}
		return nil, errStreamEndedBeforeContent
	}
	return &replayReadCloser{prefix: buffer[:n], rest: body}, nil
}

// preContentStreamError builds the provider error used when a stream fails before any content.
// Status 502 keeps it on the retryable path in ErrorClassifier and counts toward the circuit
// breaker, matching how a 5xx from the upstream is treated.
func preContentStreamError() error {
	return &providers.ProviderError{
		Type:       "upstream_stream_error",
		Message:    "upstream stream ended before first content",
		StatusCode: 502,
		Retryable:  true,
	}
}

// replayReadCloser replays the probed prefix and then continues reading the original body.
type replayReadCloser struct {
	prefix []byte
	rest   io.ReadCloser
}

func (r *replayReadCloser) Read(p []byte) (int, error) {
	if len(r.prefix) > 0 {
		n := copy(p, r.prefix)
		r.prefix = r.prefix[n:]
		return n, nil
	}
	return r.rest.Read(p)
}

func (r *replayReadCloser) Close() error {
	if r.rest != nil {
		return r.rest.Close()
	}
	return nil
}
