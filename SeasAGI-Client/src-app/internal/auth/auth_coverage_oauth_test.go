package auth

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFetchOAuthProviders_InvalidJSON(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`bad`))
	}))
	t.Cleanup(ts.Close)
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	if _, err := (&Service{}).FetchOAuthProviders(); err == nil {
		t.Fatal("expected error for invalid json")
	}
}

func TestFetchOAuthProviders_ServerErrorDefault(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(ts.Close)
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	_, err := (&Service{}).FetchOAuthProviders()
	if err == nil || err.Error() != "fetch oauth providers failed" {
		t.Fatalf("got %v", err)
	}
}

func TestFetchOAuthProviders_NetworkError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	ts.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	if _, err := (&Service{}).FetchOAuthProviders(); err == nil {
		t.Fatal("expected network error")
	}
}

func TestFetchOAuthProviders_RequestBuildError(t *testing.T) {
	t.Setenv("ENTERPRISE_API_BASE_URL", "://bad")
	if _, err := (&Service{}).FetchOAuthProviders(); err == nil {
		t.Fatal("expected request construction error")
	}
}

func TestStartOAuthLogin_OpenBrowserError(t *testing.T) {
	ts, _, _ := startOAuthEnterpriseStub(t, nil, nil)
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	orig := openBrowser
	t.Cleanup(func() { openBrowser = orig })
	openBrowser = func(string) error { return errors.New("no browser") }

	err := (&Service{}).StartOAuthLogin("google")
	if err == nil || err.Error() != "open browser: no browser" {
		t.Fatalf("got %v", err)
	}
}

func TestStartOAuthLogin_SaveTokenErrorIgnored(t *testing.T) {
	acceleratePolling(t, time.Millisecond, time.Second)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/oauth/poll" {
			_, _ = w.Write([]byte(`{"status":"completed","access_token":"tok-abcdefgh"}`))
			return
		}
		_, _ = w.Write([]byte(fmt.Sprintf(`{"session_id":"s1","authorize_url":"%s/start"}`, tsURL(r))))
	}))
	t.Cleanup(ts.Close)
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	origOpen, origSave := openBrowser, savePlatformToken
	t.Cleanup(func() { openBrowser, savePlatformToken = origOpen, origSave })
	openBrowser = func(string) error { return nil }
	savePlatformToken = func(string) error { return errors.New("keychain unavailable") }

	svc := &Service{}
	if err := svc.StartOAuthLogin("google"); err != nil {
		t.Fatalf("StartOAuthLogin() error: %v", err)
	}
	if svc.GetPlatformToken() != "tok-abcdefgh" {
		t.Fatalf("unexpected token %q", svc.GetPlatformToken())
	}
}

// tsURL extracts the base URL from a request's Host, used to build self-referential authorize URLs.
func tsURL(r *http.Request) string {
	return "http://" + r.Host
}

func TestAuthorizeOAuth_InvalidJSON(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`bad`))
	}))
	t.Cleanup(ts.Close)
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	_, _, err := (&Service{}).authorizeOAuth("google")
	if err == nil {
		t.Fatal("expected decode error")
	}
}

func TestAuthorizeOAuth_NetworkError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	ts.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	_, _, err := (&Service{}).authorizeOAuth("google")
	if err == nil {
		t.Fatal("expected network error")
	}
}

func TestAuthorizeOAuth_RequestBuildError(t *testing.T) {
	t.Setenv("ENTERPRISE_API_BASE_URL", "://bad")
	_, _, err := (&Service{}).authorizeOAuth("google")
	if err == nil {
		t.Fatal("expected request construction error")
	}
}

func TestPollOnce_InvalidJSON(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`bad`))
	}))
	t.Cleanup(ts.Close)
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	_, _, err := (&Service{}).pollOnce("s1")
	if err == nil {
		t.Fatal("expected decode error")
	}
}

func TestPollOnce_ServerErrorDefault(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(ts.Close)
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	_, _, err := (&Service{}).pollOnce("s1")
	if err == nil || err.Error() != "oauth poll failed" {
		t.Fatalf("got %v", err)
	}
}

func TestPollOnce_NetworkError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	ts.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	_, _, err := (&Service{}).pollOnce("s1")
	if err == nil {
		t.Fatal("expected network error")
	}
}

func TestPollOnce_RequestBuildError(t *testing.T) {
	t.Setenv("ENTERPRISE_API_BASE_URL", "://bad")
	_, _, err := (&Service{}).pollOnce("s1")
	if err == nil {
		t.Fatal("expected request construction error")
	}
}

// TestPollOnce_ServerWithoutOAuth (2026-12-18, replaces
// TestPollOnce_NotConfigured): with the enterprise variable unset the
// poll falls back to the platform base; a server error surfaces as-is.
func TestPollOnce_ServerWithoutOAuth(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	}))
	t.Cleanup(ts.Close)
	t.Setenv("ENTERPRISE_API_BASE_URL", "")
	t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
	_, _, err := (&Service{}).pollOnce("s1")
	if err == nil {
		t.Fatal("expected the server error to surface")
	}
}

func TestPollOnce_FailedWithoutMessage(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"failed"}`))
	}))
	t.Cleanup(ts.Close)
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	_, _, err := (&Service{}).pollOnce("s1")
	if err == nil || err.Error() != "oauth authorization failed" {
		t.Fatalf("got %v", err)
	}
}
