package usage

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// waitFor waits up to 2s for the condition to hold, used to await the async reporting goroutine.
func waitFor(t *testing.T, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// The usage event is POSTed asynchronously to /api/v1/internal/usage with the correct auth and fields.
func TestReportAsyncPostsEvent(t *testing.T) {
	type captured struct {
		auth string
		path string
		body Event
	}
	got := make(chan captured, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var ev Event
		_ = json.Unmarshal(raw, &ev)
		got <- captured{auth: r.Header.Get("Authorization"), path: r.URL.Path, body: ev}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	t.Setenv("PLATFORM_API_URL", srv.URL)
	t.Setenv("INTERNAL_API_TOKEN", "internal-token")

	ReportAsync(Event{
		RequestID:  "trace-abc",
		UserID:     "user-1",
		DeviceID:   "dev-1",
		ChannelID:  "ch-1",
		Model:      "gpt-4o-mini",
		Capability: "chat",
		LatencyMs:  12,
		StatusCode: 200,
	})

	select {
	case c := <-got:
		if c.path != "/api/v1/internal/usage" {
			t.Fatalf("上报路径 = %q，期望 /api/v1/internal/usage", c.path)
		}
		if c.auth != "Bearer internal-token" {
			t.Fatalf("鉴权头 = %q，期望 Bearer internal-token", c.auth)
		}
		if c.body.RequestID != "trace-abc" || c.body.UserID != "user-1" || c.body.ChannelID != "ch-1" {
			t.Fatalf("上报字段不完整: %+v", c.body)
		}
		if c.body.Model != "gpt-4o-mini" || c.body.StatusCode != 200 || c.body.Capability != "chat" {
			t.Fatalf("上报字段错误: %+v", c.body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("2s 内未收到用量上报")
	}
}

// Without an internal token it fails closed: no request is sent.
func TestReportAsyncSkippedWithoutToken(t *testing.T) {
	called := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called <- struct{}{}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	t.Setenv("PLATFORM_API_URL", srv.URL)
	t.Setenv("INTERNAL_API_TOKEN", "")
	t.Setenv("ADMIN_SECRET", "")

	ReportAsync(Event{RequestID: "t", UserID: "u", ChannelID: "c", Model: "m"})

	if waitFor(t, func() bool { return len(called) > 0 }) {
		t.Fatal("缺少内部令牌时不应发起上报")
	}
}

// Missing required fields means no report (any of request_id/user_id/channel_id/model empty).
func TestReportAsyncSkippedOnMissingFields(t *testing.T) {
	called := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called <- struct{}{}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	t.Setenv("PLATFORM_API_URL", srv.URL)
	t.Setenv("INTERNAL_API_TOKEN", "tok")

	ReportAsync(Event{RequestID: "t", UserID: "", ChannelID: "c", Model: "m"})

	if waitFor(t, func() bool { return len(called) > 0 }) {
		t.Fatal("必填字段缺失时不应发起上报")
	}
}

// A non-200 platform response must not affect the caller (no panic, no blocking).
func TestReportAsyncIgnoresNonOKStatus(t *testing.T) {
	done := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		done <- struct{}{}
	}))
	defer srv.Close()

	t.Setenv("PLATFORM_API_URL", srv.URL)
	t.Setenv("INTERNAL_API_TOKEN", "tok")

	ReportAsync(Event{RequestID: "t", UserID: "u", ChannelID: "c", Model: "m"})

	if !waitFor(t, func() bool { return len(done) > 0 }) {
		t.Fatal("2s 内未发出上报请求")
	}
}

// Falls back to ADMIN_SECRET (when INTERNAL_API_TOKEN is unset).
func TestReportAsyncFallsBackToAdminSecret(t *testing.T) {
	authCh := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authCh <- r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	t.Setenv("PLATFORM_API_URL", srv.URL)
	t.Setenv("INTERNAL_API_TOKEN", "")
	t.Setenv("ADMIN_SECRET", "admin-secret")

	ReportAsync(Event{RequestID: "t", UserID: "u", ChannelID: "c", Model: "m"})

	select {
	case auth := <-authCh:
		if auth != "Bearer admin-secret" {
			t.Fatalf("回退鉴权头 = %q，期望 Bearer admin-secret", auth)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("2s 内未收到上报请求")
	}
}
