package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"sync"
)

// TM-6 (2026-12-17): in-process accumulators for Token Market activity.
// The buyer side counts what this client consumed through grants; the
// seller side counts what this client's node served. The app layer
// drains them every 30s and reports to the platform — only when
// non-empty. Counts are best-effort mirrors of the relay ledger: the
// platform remains the metering authority.

type MarketActivityEntry struct {
	Role         string `json:"role"` // buyer | seller
	GrantID      string `json:"grant_id"`
	Model        string `json:"model"`
	Requests     int64  `json:"requests"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	// Errors counts calls in the window whose final outcome was an
	// error (final status >= 400 or the call ended in error), so the
	// platform can compute an error rate per grant (P0 reconciliation).
	Errors int64 `json:"error_count"`
}

type activityKey struct {
	role, grantID, model string
}

var marketActivity = struct {
	sync.Mutex
	entries map[activityKey]*MarketActivityEntry
}{entries: map[activityKey]*MarketActivityEntry{}}

func recordMarketActivity(role, grantID, model string, input, output int64) {
	recordMarketActivityResult(role, grantID, model, input, output, false)
}

// recordMarketActivityResult is recordMarketActivity with the call's
// final outcome: failed calls also count as requests and additionally
// increment the window's error count.
func recordMarketActivityResult(role, grantID, model string, input, output int64, failed bool) {
	if grantID == "" {
		return
	}
	marketActivity.Lock()
	defer marketActivity.Unlock()
	k := activityKey{role, grantID, model}
	e, ok := marketActivity.entries[k]
	if !ok {
		e = &MarketActivityEntry{Role: role, GrantID: grantID, Model: model}
		marketActivity.entries[k] = e
	}
	e.Requests++
	e.InputTokens += input
	e.OutputTokens += output
	if failed {
		e.Errors++
	}
}

// DrainMarketActivity returns the accumulated entries and resets the
// accumulator. The caller re-adds them on report failure via
// RestoreMarketActivity.
func DrainMarketActivity() []MarketActivityEntry {
	marketActivity.Lock()
	defer marketActivity.Unlock()
	out := make([]MarketActivityEntry, 0, len(marketActivity.entries))
	for _, e := range marketActivity.entries {
		out = append(out, *e)
	}
	marketActivity.entries = map[activityKey]*MarketActivityEntry{}
	return out
}

// RestoreMarketActivity merges entries back (used when a report POST
// fails, so counts are not lost).
func RestoreMarketActivity(entries []MarketActivityEntry) {
	marketActivity.Lock()
	defer marketActivity.Unlock()
	for _, in := range entries {
		k := activityKey{in.Role, in.GrantID, in.Model}
		e, ok := marketActivity.entries[k]
		if !ok {
			cp := in
			marketActivity.entries[k] = &cp
			continue
		}
		e.Requests += in.Requests
		e.InputTokens += in.InputTokens
		e.OutputTokens += in.OutputTokens
		e.Errors += in.Errors
	}
}

// extractUsage pulls (input, output) token counts out of a response
// payload tail: a top-level "usage" object (OpenAI-style), an
// Anthropic "usage" object, or the last usage object in an SSE stream.
func extractUsage(tail []byte) (int64, int64) {
	// SSE: scan data lines from the end for one carrying usage.
	if idx := bytes.LastIndex(tail, []byte(`"usage"`)); idx >= 0 {
		start := bytes.LastIndex(tail[:idx], []byte("{"))
		if start >= 0 {
			if in, out, ok := parseUsageObject(tail[start:]); ok {
				return in, out
			}
		}
	}
	var payload struct {
		Usage map[string]any `json:"usage"`
	}
	if json.Unmarshal(tail, &payload) == nil && payload.Usage != nil {
		return usageNumbers(payload.Usage)
	}
	return 0, 0
}

func parseUsageObject(fragment []byte) (int64, int64, bool) {
	// Find the balanced object that contains the usage key.
	depth := 0
	end := -1
	for i, b := range fragment {
		switch b {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				end = i + 1
			}
		}
		if end > 0 {
			break
		}
	}
	if end <= 0 {
		return 0, 0, false
	}
	var obj map[string]any
	if json.Unmarshal(fragment[:end], &obj) != nil {
		return 0, 0, false
	}
	if u, ok := obj["usage"].(map[string]any); ok {
		in, out := usageNumbers(u)
		return in, out, true
	}
	return 0, 0, false
}

func usageNumbers(u map[string]any) (int64, int64) {
	get := func(keys ...string) int64 {
		for _, k := range keys {
			if v, ok := u[k].(float64); ok {
				return int64(v)
			}
		}
		return 0
	}
	in := get("prompt_tokens", "input_tokens")
	out := get("completion_tokens", "output_tokens")
	return in, out
}

// usageTailReader wraps a response body, keeping the last bytes so the
// usage object can be extracted when the body is fully read, then
// records one buyer-side activity entry.
type usageTailReader struct {
	io.ReadCloser
	tail    []byte
	grantID string
	model   string
	done    bool
}

const usageTailSize = 16 << 10

func (r *usageTailReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if n > 0 {
		r.tail = append(r.tail, p[:n]...)
		if len(r.tail) > usageTailSize {
			r.tail = r.tail[len(r.tail)-usageTailSize:]
		}
	}
	if err == io.EOF {
		r.finish()
	}
	return n, err
}

func (r *usageTailReader) Close() error {
	r.finish()
	return r.ReadCloser.Close()
}

func (r *usageTailReader) finish() {
	if r.done {
		return
	}
	r.done = true
	in, out := extractUsage(r.tail)
	recordMarketActivity("buyer", r.grantID, r.model, in, out)
}

// usageCaptureWriter wraps an http.ResponseWriter (seller node side),
// capturing the response tail for usage extraction.
type usageCaptureWriter struct {
	http.ResponseWriter
	tail   []byte
	status int
}

func (w *usageCaptureWriter) Write(p []byte) (int, error) {
	w.tail = append(w.tail, p...)
	if len(w.tail) > usageTailSize {
		w.tail = w.tail[len(w.tail)-usageTailSize:]
	}
	return w.ResponseWriter.Write(p)
}

func (w *usageCaptureWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *usageCaptureWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
