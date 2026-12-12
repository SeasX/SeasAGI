package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"
	"time"
)

func TestClassify408IsRetryableTimeout(t *testing.T) {
	class, retryable := NewErrorClassifier().Classify(http.StatusRequestTimeout, "request timeout")
	if class != ErrorClassTimeout || !retryable {
		t.Fatalf("408 -> (%s, %v), want (timeout, true)", class, retryable)
	}
}

func TestClassifyStatusZeroTransportMessages(t *testing.T) {
	ec := NewErrorClassifier()
	cases := []struct {
		msg       string
		class     ErrorClass
		retryable bool
	}{
		{`Post "https://x/v1/chat/completions": dial tcp: lookup x: no such host`, ErrorClassNetwork, true},
		{"dial tcp 127.0.0.1:1: connect: connection refused", ErrorClassNetwork, true},
		{"read tcp: connection reset by peer", ErrorClassNetwork, true},
		{"net/http: TLS handshake timeout", ErrorClassTimeout, true},
		{"context deadline exceeded (Client.Timeout exceeded while awaiting headers)", ErrorClassTimeout, true},
		{"unexpected EOF", ErrorClassNetwork, true},
		{"context canceled", ErrorClassCanceled, false},
		{"azure deployment_name is required", ErrorClassUnknown, false},
	}
	for _, tc := range cases {
		class, retryable := ec.Classify(0, tc.msg)
		if class != tc.class || retryable != tc.retryable {
			t.Errorf("Classify(0, %q) = (%s, %v), want (%s, %v)", tc.msg, class, retryable, tc.class, tc.retryable)
		}
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o wait" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

func TestClassifyErrorByType(t *testing.T) {
	ec := NewErrorClassifier()
	cases := []struct {
		name      string
		err       error
		class     ErrorClass
		retryable bool
	}{
		{"dns", &net.DNSError{Err: "nxdomain", Name: "api.example"}, ErrorClassNetwork, true},
		{"op-error", &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}, ErrorClassNetwork, true},
		{"net-timeout", fmt.Errorf("wrapped: %w", timeoutErr{}), ErrorClassTimeout, true},
		{"deadline", context.DeadlineExceeded, ErrorClassTimeout, true},
		{"eof", io.ErrUnexpectedEOF, ErrorClassNetwork, true},
		{"reset", fmt.Errorf("read: %w", syscall.ECONNRESET), ErrorClassNetwork, true},
		{"canceled", fmt.Errorf("do: %w", context.Canceled), ErrorClassCanceled, false},
		{"plain", errors.New("marshal failed"), ErrorClassUnknown, false},
	}
	for _, tc := range cases {
		class, retryable := ec.ClassifyError(tc.err)
		if class != tc.class || retryable != tc.retryable {
			t.Errorf("%s: ClassifyError = (%s, %v), want (%s, %v)", tc.name, class, retryable, tc.class, tc.retryable)
		}
	}
}

// The adapters wrap transport failures as ProviderError{StatusCode: 0, Retryable: true}; the
// classifier must honor that flag even when the message is not recognized.
func TestClassifyErrorHonorsProviderRetryableFlag(t *testing.T) {
	ec := NewErrorClassifier()
	pe := &ProviderError{Type: "network_error", Message: "something odd happened", Retryable: true}
	class, retryable := ec.ClassifyError(pe)
	if !retryable || class != ErrorClassNetwork {
		t.Fatalf("network_error ProviderError -> (%s, %v), want (network, true)", class, retryable)
	}
	if _, retryable := ec.ClassifyError(&ProviderError{Type: "upstream_error", StatusCode: 408, Message: "timeout"}); !retryable {
		t.Fatal("408 ProviderError must be retryable")
	}
	if _, retryable := ec.ClassifyError(&ProviderError{Type: "upstream_error", StatusCode: 400, Message: "bad"}); retryable {
		t.Fatal("400 ProviderError must not be retryable")
	}
}

// A real connection failure through an executor yields a retryable network error.
func TestExecutorConnectionRefusedIsRetryable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens any more: connection refused

	_, err := (&OpenAIExecutor{}).ChatCompletions(context.Background(), &ProviderConfig{BaseURL: url, APIKey: "k"}, &UpstreamRequest{Model: "m"})
	if err == nil {
		t.Fatal("expected a connection error")
	}
	pe, ok := err.(*ProviderError)
	if !ok || pe.StatusCode != 0 || !pe.Retryable || pe.Type != "network_error" {
		t.Fatalf("err = %#v, want retryable network_error", err)
	}
	if _, retryable := NewErrorClassifier().ClassifyError(err); !retryable {
		t.Fatal("classifier must treat connection refused as retryable")
	}
}

func TestExecutorCallerCancelIsNotRetryable(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(block)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	_, err := (&OpenAIExecutor{}).ChatCompletions(ctx, &ProviderConfig{BaseURL: srv.URL, APIKey: "k"}, &UpstreamRequest{Model: "m"})
	pe, ok := err.(*ProviderError)
	if !ok || pe.Retryable {
		t.Fatalf("err = %#v, want non-retryable cancellation", err)
	}
	if _, retryable := NewErrorClassifier().ClassifyError(err); retryable {
		t.Fatal("a caller cancellation must never be retried")
	}
}

func TestChannelVersusRequestLevelClientErrors(t *testing.T) {
	channel := []struct {
		status int
		msg    string
	}{
		{401, "invalid x-api-key"},
		{403, "forbidden"},
		{404, "model not found"},
		{402, "payment required"},
		{400, "Your credit balance is too low to access the API"},
		{400, `{"error":{"code":"insufficient_quota"}}`},
	}
	for _, c := range channel {
		if !IsChannelLevelClientError(c.status, c.msg) {
			t.Errorf("(%d, %q) should be channel-level", c.status, c.msg)
		}
		if IsRequestLevelClientError(c.status, c.msg) {
			t.Errorf("(%d, %q) must not be request-level", c.status, c.msg)
		}
	}
	request := []struct {
		status int
		msg    string
	}{
		{400, "messages: field required"},
		{400, "prompt is too long: 250000 tokens > 200000 maximum"},
		{413, "payload too large"},
		{422, "validation error"},
	}
	for _, c := range request {
		if IsChannelLevelClientError(c.status, c.msg) {
			t.Errorf("(%d, %q) must not be channel-level", c.status, c.msg)
		}
		if !IsRequestLevelClientError(c.status, c.msg) {
			t.Errorf("(%d, %q) should be request-level", c.status, c.msg)
		}
	}
	for _, status := range []int{408, 429, 500, 503} {
		if IsChannelLevelClientError(status, "") || IsRequestLevelClientError(status, "") {
			t.Errorf("status %d is neither a channel- nor a request-level client error", status)
		}
	}
}
