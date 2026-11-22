package relay

import (
	"bytes"
	"errors"
	"io"
)

// streamProbeLimit is the number of bytes read before the relay commits response headers.
// It is large enough for a typical first SSE frame.
const streamProbeLimit = 32 * 1024

var errStreamEndedBeforeContent = errors.New("upstream stream ended before first content")

// peekStreamFirstChunk reads the first chunk of an SSE response before any header is written.
//
// If the upstream returns 200 and closes without writing anything, the relay reports a 502 with a
// retryable error instead of committing an empty stream. When bytes arrive, they are replayed by
// the returned reader so the client receives the exact upstream payload.
func peekStreamFirstChunk(body io.Reader) ([]byte, io.Reader, error) {
	buffer := make([]byte, streamProbeLimit)
	n, err := body.Read(buffer)
	if n == 0 {
		_ = err
		return nil, nil, errStreamEndedBeforeContent
	}
	prefix := buffer[:n]
	return prefix, io.MultiReader(bytes.NewReader(prefix), body), nil
}
