package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// DoPlatformRequestContext must abort the in-flight request when the
// caller's context deadline passes — this is what gives the client
// heartbeat its hard 60-second give-up (app_heartbeat.go) so a stuck
// connection frees both ends instead of hanging.
func TestDoPlatformRequestContextDeadlineAbortsRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Hang until the client goes away (or a generous cap so the
		// test can never wedge).
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer srv.Close()

	SetPlatformAPIBaseURL(srv.URL)
	t.Cleanup(func() { SetPlatformAPIBaseURL("") })

	svc := &Service{info: AuthInfo{IsLoggedIn: true}, token: "tok"}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, _, err := svc.DoPlatformRequestContext(ctx, http.MethodGet, "/client/presence", nil)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected an error when the context deadline aborts the request")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("request took %v; the 150ms context deadline should have aborted it", elapsed)
	}
}

// A request that answers in time passes through untouched.
func TestDoPlatformRequestContextSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	SetPlatformAPIBaseURL(srv.URL)
	t.Cleanup(func() { SetPlatformAPIBaseURL("") })

	svc := &Service{info: AuthInfo{IsLoggedIn: true}, token: "tok"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	status, body, err := svc.DoPlatformRequestContext(ctx, http.MethodGet, "/client/messages", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status != http.StatusOK || string(body) != `{"ok":true}` {
		t.Fatalf("status=%d body=%s, want 200 {\"ok\":true}", status, body)
	}
}
