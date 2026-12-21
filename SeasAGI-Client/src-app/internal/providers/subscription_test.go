package providers

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// newTokenServer starts a token endpoint that returns a fixed token and counts calls.
func newTokenServer(t *testing.T) (*httptest.Server, *int32) {
	t.Helper()
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-2","expires_in":3600,"token_type":"Bearer"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// P2-6: when a subscription account is configured, prefer the OAuth token, and do not hit the token endpoint again while the cache is valid.
func TestResolveCredentialsPrefersOAuth(t *testing.T) {
	srv, calls := newTokenServer(t)
	refresher := NewOAuthTokenRefresher(time.Minute)

	cfg := SubscriptionCredentials{
		ChannelID:      "ch-1",
		RefreshToken:   "rt-1",
		ClientID:       "cid",
		ClientSecret:   "sec",
		TokenURL:       srv.URL,
		APIKeyFallback: "sk-local",
	}
	credential, mode, err := refresher.ResolveCredentials(cfg)
	if err != nil {
		t.Fatalf("ResolveCredentials error: %v", err)
	}
	if credential != "at-1" || mode != CredentialModeOAuth {
		t.Fatalf("credential/mode = %q/%q, want at-1/oauth", credential, mode)
	}

	// The second call should hit the cache and not request the token endpoint again.
	if _, _, err := refresher.ResolveCredentials(cfg); err != nil {
		t.Fatalf("second ResolveCredentials error: %v", err)
	}
	if got := atomic.LoadInt32(calls); got != 1 {
		t.Fatalf("token endpoint called %d times, want 1", got)
	}
}

// P2-6: on refresh failure with an API Key configured, degrade instead of failing the whole chain.
func TestResolveCredentialsFallsBackToAPIKey(t *testing.T) {
	srv, _ := newTokenServer(t)
	srv.Close() // Endpoint unreachable, simulating a refresh failure

	refresher := NewOAuthTokenRefresher(time.Minute)
	credential, mode, err := refresher.ResolveCredentials(SubscriptionCredentials{
		ChannelID:      "ch-1",
		RefreshToken:   "rt-1",
		TokenURL:       srv.URL,
		APIKeyFallback: "sk-local",
	})
	if err != nil {
		t.Fatalf("ResolveCredentials error: %v", err)
	}
	if credential != "sk-local" || mode != CredentialModeAPIKey {
		t.Fatalf("credential/mode = %q/%q, want sk-local/api_key", credential, mode)
	}
}

// P2-6: on refresh failure with no fallback API Key, it must return an explicit error (never silently send unauthenticated requests).
func TestResolveCredentialsExplicitErrorWithoutFallback(t *testing.T) {
	srv, _ := newTokenServer(t)
	srv.Close()

	refresher := NewOAuthTokenRefresher(time.Minute)
	credential, mode, err := refresher.ResolveCredentials(SubscriptionCredentials{
		ChannelID:    "ch-1",
		RefreshToken: "rt-1",
		TokenURL:     srv.URL,
	})
	if err == nil {
		t.Fatal("expected error when refresh fails without api key fallback")
	}
	if credential != "" || mode != CredentialModeOAuth {
		t.Fatalf("credential/mode = %q/%q, want empty/oauth", credential, mode)
	}
}

// P2-6: when OAuth is not configured, return according to API Key / none.
func TestResolveCredentialsWithoutOAuth(t *testing.T) {
	refresher := NewOAuthTokenRefresher(time.Minute)

	credential, mode, err := refresher.ResolveCredentials(SubscriptionCredentials{ChannelID: "ch-1", APIKeyFallback: "sk"})
	if err != nil || credential != "sk" || mode != CredentialModeAPIKey {
		t.Fatalf("api key path = %q/%q/%v", credential, mode, err)
	}

	credential, mode, err = refresher.ResolveCredentials(SubscriptionCredentials{ChannelID: "ch-2"})
	if err == nil || credential != "" || mode != CredentialModeNone {
		t.Fatalf("none path = %q/%q/%v, want an explicit error (never an empty credential with a nil error)", credential, mode, err)
	}
}

// P2-6: the status snapshot records refresh time and error summary, and does not leak token plaintext.
func TestRefreshNowAndStatus(t *testing.T) {
	srv, _ := newTokenServer(t)
	refresher := NewOAuthTokenRefresher(time.Minute)

	if _, err := refresher.RefreshNow("ch-1", "rt-1", "cid", "sec", srv.URL); err != nil {
		t.Fatalf("RefreshNow error: %v", err)
	}
	status := refresher.Status("ch-1")
	if !status.Cached || status.LastRefreshAt == nil || status.LastError != "" {
		t.Fatalf("unexpected status after success: %+v", status)
	}
	if status.ExpiresAt == nil || status.ExpiresInSec <= 0 {
		t.Fatalf("expiry not reported: %+v", status)
	}

	closed, _ := newTokenServer(t)
	closed.Close()
	if _, err := refresher.RefreshNow("ch-2", "rt-1", "cid", "sec", closed.URL); err == nil {
		t.Fatal("expected RefreshNow error against closed endpoint")
	}
	failed := refresher.Status("ch-2")
	if failed.LastError == "" || failed.LastAttemptAt == nil {
		t.Fatalf("failure not recorded: %+v", failed)
	}

	if _, err := refresher.RefreshNow("ch-3", "", "", "", ""); err == nil {
		t.Fatal("expected error when refresh config is incomplete")
	}
}
