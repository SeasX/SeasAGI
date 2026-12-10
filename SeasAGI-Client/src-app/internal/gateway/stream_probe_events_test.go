package gateway

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// trackingBody records whether the probe closed the upstream body and how much of it was read.
type trackingBody struct {
	r      io.Reader
	closed bool
}

func (b *trackingBody) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *trackingBody) Close() error               { b.closed = true; return nil }

func newTrackingBody(s string) *trackingBody { return &trackingBody{r: strings.NewReader(s)} }

// failingBody returns the payload and then a read error instead of EOF (a broken connection).
type failingBody struct {
	r      io.Reader
	closed bool
}

func (b *failingBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err == io.EOF {
		return n, errors.New("read tcp: connection reset by peer")
	}
	return n, err
}
func (b *failingBody) Close() error { b.closed = true; return nil }

func sse(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		b.WriteString(e)
		b.WriteString("\n\n")
	}
	return b.String()
}

// Startup placeholders are held back and replayed byte-for-byte, in order, once real output arrives.
func TestStreamProbeBuffersStartupEventsAndReplays(t *testing.T) {
	cases := map[string]string{
		"openai-chat": sse(
			`: keep-alive`,
			`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`,
			`data: {"id":"c1","object":"chat.completion.chunk","choices":[]}`,
			`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"hello"}}]}`,
			`data: [DONE]`,
		),
		"openai-chat-tool-call": sse(
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":null,"tool_calls":[]}}]}`,
			`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"ls","arguments":""}}]}}]}`,
		),
		"anthropic": sse(
			"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"usage\":{\"input_tokens\":3}}}",
			"event: ping\ndata: {\"type\":\"ping\"}",
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}",
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hello\"}}",
			"event: message_stop\ndata: {\"type\":\"message_stop\"}",
		),
		"anthropic-tool-use": sse(
			"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"content\":[]}}",
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"ls\",\"input\":{}}}",
		),
		"responses": sse(
			"event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\",\"output\":[]}}",
			"event: response.in_progress\ndata: {\"type\":\"response.in_progress\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\",\"output\":[]}}",
			"event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":{\"type\":\"message\",\"role\":\"assistant\",\"content\":[]}}",
			"event: response.content_part.added\ndata: {\"type\":\"response.content_part.added\",\"part\":{\"type\":\"output_text\",\"text\":\"\"}}",
			"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}",
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\"}}",
		),
		"responses-function-call": sse(
			"event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"output\":[]}}",
			"event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"item\":{\"type\":\"function_call\",\"name\":\"ls\",\"arguments\":\"\"}}",
		),
		"crlf-line-endings":              "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\r\n\r\ndata: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\r\n\r\n",
		"final-event-without-blank-line": "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}",
	}
	for name, payload := range cases {
		t.Run(name, func(t *testing.T) {
			body := newTrackingBody(payload)
			probed, err := peekStreamStart(body)
			if err != nil {
				t.Fatalf("probe rejected a valid stream: %v", err)
			}
			if body.closed {
				t.Fatal("a committed stream must not be closed by the probe")
			}
			replayed, err := io.ReadAll(probed)
			if err != nil {
				t.Fatalf("read replay: %v", err)
			}
			if string(replayed) != payload {
				t.Fatalf("replay mismatch:\n got: %q\nwant: %q", replayed, payload)
			}
			_ = probed.Close()
			if !body.closed {
				t.Fatal("closing the replay must close the upstream body")
			}
		})
	}
}

// The probe commits at the first output event and does not read the rest of the stream ahead of time.
func TestStreamProbeCommitsAtFirstOutputWithoutDraining(t *testing.T) {
	first := sse(`data: {"choices":[{"delta":{"role":"assistant"}}]}`, `data: {"choices":[{"delta":{"content":"a"}}]}`)
	reader, writer := io.Pipe()
	go func() {
		_, _ = io.WriteString(writer, first)
		// The rest of the stream is not available yet; the probe must return without it.
	}()
	done := make(chan error, 1)
	go func() {
		probed, err := peekStreamStart(reader)
		if err == nil {
			buf := make([]byte, len(first))
			_, err = io.ReadFull(probed, buf)
			if err == nil && string(buf) != first {
				err = errors.New("unexpected replay: " + string(buf))
			}
		}
		done <- err
	}()
	if err := <-done; err != nil {
		t.Fatalf("probe should commit at the first output event: %v", err)
	}
	_ = writer.Close()
}

// Errors delivered inside a 200 stream before any output, and streams that end or break before
// output, are retryable failures; the buffered placeholders are discarded and the body closed.
func TestStreamProbeRejectsFailuresBeforeFirstOutput(t *testing.T) {
	cases := map[string]struct {
		payload    string
		wantDetail string
	}{
		"empty":          {payload: ""},
		"only-keepalive": {payload: sse(`: ping`, `: ping`)},
		"openai-role-then-eof": {
			payload: sse(`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`),
		},
		"openai-done-without-output": {
			payload: sse(`data: {"choices":[{"index":0,"delta":{"role":"assistant"}}]}`, `data: [DONE]`),
		},
		"openai-error-chunk": {
			payload: sse(
				`data: {"choices":[{"index":0,"delta":{"role":"assistant"}}]}`,
				`data: {"error":{"message":"The server had an error while processing your request","type":"server_error"}}`,
			),
			wantDetail: "server_error",
		},
		"openai-finish-reason-error": {
			payload:    sse(`data: {"choices":[{"index":0,"delta":{},"finish_reason":"error"}]}`),
			wantDetail: "finish_reason=error",
		},
		"anthropic-placeholders-then-eof": {
			payload: sse(
				"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"content\":[]}}",
				"event: ping\ndata: {\"type\":\"ping\"}",
				"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}",
			),
		},
		"anthropic-error-event": {
			payload: sse(
				"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"content\":[]}}",
				"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}",
			),
			wantDetail: "overloaded_error",
		},
		"responses-failed": {
			payload: sse(
				"event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"output\":[]}}",
				"event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\",\"error\":{\"code\":\"server_error\",\"message\":\"boom\"}}}",
			),
			wantDetail: "boom",
		},
		"responses-incomplete": {
			payload: sse(
				"event: response.in_progress\ndata: {\"type\":\"response.in_progress\",\"response\":{\"output\":[]}}",
				"event: response.incomplete\ndata: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\",\"incomplete_details\":{\"reason\":\"max_output_tokens\"}}}",
			),
			wantDetail: "max_output_tokens",
		},
		"responses-error-event": {
			payload:    sse("event: error\ndata: {\"type\":\"error\",\"code\":\"rate_limit_exceeded\",\"message\":\"slow down\"}"),
			wantDetail: "slow down",
		},
		"responses-completed-with-failed-status": {
			payload:    sse("data: {\"type\":\"response.completed\",\"response\":{\"status\":\"failed\",\"error\":{\"message\":\"upstream exploded\"}}}"),
			wantDetail: "upstream exploded",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			body := newTrackingBody(tc.payload)
			probed, err := peekStreamStart(body)
			if err == nil {
				_ = probed.Close()
				t.Fatal("probe must reject a stream that fails before its first output")
			}
			if !body.closed {
				t.Fatal("a rejected stream must be closed so the connection is released")
			}
			pe, ok := preContentStreamError(err).(*providers.ProviderError)
			if !ok || !pe.Retryable || pe.StatusCode != 502 {
				t.Fatalf("pre-content failure must map to a retryable 502, got %#v", preContentStreamError(err))
			}
			if tc.wantDetail != "" && !strings.Contains(pe.Message, tc.wantDetail) {
				t.Fatalf("error %q should carry the upstream detail %q", pe.Message, tc.wantDetail)
			}
		})
	}
}

func TestStreamProbeRejectsBrokenConnectionAfterPlaceholders(t *testing.T) {
	body := &failingBody{r: strings.NewReader(sse(`data: {"choices":[{"delta":{"role":"assistant"}}]}`))}
	if _, err := peekStreamStart(body); err == nil || !errors.Is(err, errStreamEndedBeforeContent) {
		t.Fatalf("broken connection before output must be a pre-content failure, got %v", err)
	}
	if !body.closed {
		t.Fatal("body must be closed")
	}
}

// A body that is not an event stream (e.g. an upstream that ignored stream=true) passes through untouched.
func TestStreamProbePassesThroughNonSSEBody(t *testing.T) {
	payload := `{"id":"chatcmpl-1","object":"chat.completion","choices":[{"message":{"role":"assistant","content":"hi"}}]}`
	probed, err := peekStreamStart(newTrackingBody(payload))
	if err != nil {
		t.Fatalf("non-SSE body must not be rejected: %v", err)
	}
	got, _ := io.ReadAll(probed)
	if string(got) != payload {
		t.Fatalf("non-SSE body altered: %q", got)
	}
}

// Placeholder-only streams beyond the buffering limit are committed rather than buffered without bound.
func TestStreamProbeCommitsWhenStartupBufferIsFull(t *testing.T) {
	var b strings.Builder
	for i := 0; i < streamProbeMaxStartupEvents+10; i++ {
		b.WriteString(": keep-alive\n\n")
	}
	b.WriteString("data: {\"choices\":[{\"delta\":{\"content\":\"late\"}}]}\n\n")
	probed, err := peekStreamStart(newTrackingBody(b.String()))
	if err != nil {
		t.Fatalf("long placeholder runs must commit instead of failing: %v", err)
	}
	got, _ := io.ReadAll(probed)
	if string(got) != b.String() {
		t.Fatal("replay after the buffer limit must still be lossless")
	}
}
