package providers

// Bundled Google client secrets (2026-12-20 ruling): mapping by
// client id, and the refresh-path fallback — a Google channel
// with no stored secret refreshes with the bundled installed-app
// secret, while an explicitly configured secret always wins.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestBundledGoogleClientSecretMapping(t *testing.T) {
	gemini := BundledGoogleClientSecret(GeminiOAuthClientID)
	antigravity := BundledGoogleClientSecret(AntigravityOAuthClientID)
	if !strings.HasPrefix(gemini, "GOCSPX-") {
		t.Fatalf("gemini bundled secret has the wrong shape (len %d)", len(gemini))
	}
	if !strings.HasPrefix(antigravity, "GOCSPX-") {
		t.Fatalf("antigravity bundled secret has the wrong shape (len %d)", len(antigravity))
	}
	if gemini == antigravity {
		t.Fatal("the two bundled secrets must differ")
	}
	if got := BundledGoogleClientSecret("some-other-client"); got != "" {
		t.Fatalf("unknown client id: got %q, want empty", got)
	}
	if got := googleClientSecretOrBundled(GeminiOAuthClientID, "explicit-secret"); got != "explicit-secret" {
		t.Fatalf("explicit secret must win, got %q", got)
	}
	if got := googleClientSecretOrBundled(CodexOAuthClientID, ""); got != "" {
		t.Fatalf("non-Google client with no secret: got %q, want empty", got)
	}
}

// refreshFormCapture runs one refresh against a fake token
// endpoint and returns the form the refresher sent.
func refreshFormCapture(t *testing.T, clientID, clientSecret string) url.Values {
	t.Helper()
	var form url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err == nil {
			form = r.Form
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600,"token_type":"Bearer"}`))
	}))
	t.Cleanup(srv.Close)
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	r := NewOAuthTokenRefresher(time.Minute)
	r.httpClient = &http.Client{Transport: rewriteTransport{target: target}}
	if _, err := r.RefreshNow("ch-google", "rt-1", clientID, clientSecret, GeminiOAuthTokenURL); err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	return form
}

func TestRefreshFallsBackToBundledGoogleSecret(t *testing.T) {
	form := refreshFormCapture(t, GeminiOAuthClientID, "")
	if got := form.Get("client_secret"); got != GeminiOAuthClientSecret {
		t.Fatalf("refresh sent client_secret of len %d, want the bundled Gemini secret", len(got))
	}
	form = refreshFormCapture(t, AntigravityOAuthClientID, "")
	if got := form.Get("client_secret"); got != AntigravityOAuthClientSecret {
		t.Fatalf("refresh sent client_secret of len %d, want the bundled Antigravity secret", len(got))
	}
	form = refreshFormCapture(t, GeminiOAuthClientID, "explicit-secret")
	if got := form.Get("client_secret"); got != "explicit-secret" {
		t.Fatalf("explicit secret must win on refresh, got len %d", len(got))
	}
}
