package providers

// PX-15 (2026-12-20): hop marker tests — outbound stamping
// through the shared transport, no duplicate stamping, and the
// inbound loop detection helper.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStampHopHeaderAppendsOnce(t *testing.T) {
	req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:8317/v1/chat/completions", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	stampHopHeader(req)
	if got := req.Header.Get(HopHeader); got != GatewayInstanceID() {
		t.Fatalf("hop header = %q, want this instance's id", got)
	}
	stampHopHeader(req)
	if got := req.Header.Get(HopHeader); got != GatewayInstanceID() {
		t.Fatalf("second stamp duplicated the id: %q", got)
	}
	// A foreign instance's id is preserved and this one appended.
	req.Header.Set(HopHeader, "other-instance")
	stampHopHeader(req)
	if got := req.Header.Get(HopHeader); got != "other-instance, "+GatewayInstanceID() {
		t.Fatalf("hop header = %q, want the chain preserved", got)
	}
}

func TestRequestLoopedBack(t *testing.T) {
	req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:4318/v1/chat/completions", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if RequestLoopedBack(req.Header) {
		t.Fatal("an unstamped request must not read as looped")
	}
	req.Header.Set(HopHeader, "other-instance")
	if RequestLoopedBack(req.Header) {
		t.Fatal("a different instance's id is a legitimate chain, not a loop")
	}
	req.Header.Set(HopHeader, "other-instance, "+GatewayInstanceID())
	if !RequestLoopedBack(req.Header) {
		t.Fatal("this instance's id in the list must read as looped back")
	}
}

func TestSharedTransportStampsOutboundRequests(t *testing.T) {
	var seen string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get(HopHeader)
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()

	req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := sharedTransportSwitch.RoundTrip(req)
	if err != nil {
		t.Fatalf("round trip: %v", err)
	}
	_ = resp.Body.Close()
	if seen != GatewayInstanceID() {
		t.Fatalf("upstream saw hop header %q, want this instance's id", seen)
	}
	if req.Header.Get(HopHeader) != "" {
		t.Fatalf("the caller's original request must stay unstamped, got %q", req.Header.Get(HopHeader))
	}
	_ = strings.TrimSpace
}
