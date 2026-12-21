package providers

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAntigravityAuthorizeURLParams(t *testing.T) {
	raw := AntigravityAuthorizeURL("state-123", "challenge-abc", AntigravityOAuthRedirectURI)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse authorize URL: %v", err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != AntigravityOAuthAuthorizeURL {
		t.Fatalf("authorize endpoint = %q, want %q", got, AntigravityOAuthAuthorizeURL)
	}
	q := u.Query()
	want := map[string]string{
		"response_type":         "code",
		"client_id":             AntigravityOAuthClientID,
		"redirect_uri":          "http://localhost:51121/oauth-callback",
		"scope":                 AntigravityOAuthScopes,
		"state":                 "state-123",
		"code_challenge":        "challenge-abc",
		"code_challenge_method": "S256",
		"access_type":           "offline",
		"prompt":                "consent",
	}
	for k, v := range want {
		if got := q.Get(k); got != v {
			t.Errorf("authorize param %s = %q, want %q", k, got, v)
		}
	}
	// The desktop profile carries six scopes including aicode.
	if !strings.Contains(AntigravityOAuthScopes, "auth/aicode") {
		t.Errorf("scopes must include aicode: %q", AntigravityOAuthScopes)
	}
	if q.Has("client_secret") {
		t.Errorf("authorize URL must never carry the client secret")
	}
}

// runAntigravityLoginAgainst mirrors the Gemini harness: token at /,
// discovery at /v1internal:loadCodeAssist on one test server.
func runAntigravityLoginAgainst(t *testing.T, tokenHandler, assistHandler http.HandlerFunc, callbackQuery func(state string) string) (*AntigravityLoginResult, error, *atomic.Int32, *[]byte, *string) {
	t.Helper()
	var tokenCalls atomic.Int32
	var capturedBody []byte
	var capturedUA string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		capturedBody, _ = io.ReadAll(r.Body)
		tokenHandler(w, r)
	})
	mux.HandleFunc("/v1internal:loadCodeAssist", func(w http.ResponseWriter, r *http.Request) {
		capturedUA = r.Header.Get("User-Agent")
		assistHandler(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	openBrowser := func(authorizeURL string) error {
		u, err := url.Parse(authorizeURL)
		if err != nil {
			return err
		}
		redirect := u.Query().Get("redirect_uri")
		resp, err := http.Get(redirect + "?" + callbackQuery(u.Query().Get("state")))
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	result, err := RunAntigravitySubscriptionLogin(context.Background(), AntigravityLoginOptions{
		OpenBrowser:       openBrowser,
		ClientSecret:      "test-secret",
		TokenURL:          srv.URL,
		CodeAssistBaseURL: srv.URL,
		ListenAddr:        "127.0.0.1:0",
		Timeout:           10 * time.Second,
	})
	return result, err, &tokenCalls, &capturedBody, &capturedUA
}

func okAntigravityToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-1","expires_in":3600,"token_type":"Bearer"}`))
}

func okAntigravityAssist(w http.ResponseWriter, r *http.Request) {
	if got := r.Header.Get("Authorization"); got != "Bearer at-1" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"cloudaicompanionProject":"ag-proj-1","currentTier":{"id":"free-tier"}}`))
}

func TestAntigravityLoginFullFlow(t *testing.T) {
	result, err, calls, body, ua := runAntigravityLoginAgainst(t, okAntigravityToken, okAntigravityAssist,
		func(state string) string {
			return url.Values{"code": {"auth-code-1"}, "state": {state}}.Encode()
		})
	if err != nil {
		t.Fatalf("login flow: %v", err)
	}
	if result.Token.AccessToken != "at-1" || result.Token.RefreshToken != "rt-1" {
		t.Fatalf("unexpected token info: %+v", result.Token)
	}
	if result.ProjectID != "ag-proj-1" || result.TierID != "free-tier" || result.DiscoveryErr != nil {
		t.Fatalf("discovery = project %q tier %q err %v", result.ProjectID, result.TierID, result.DiscoveryErr)
	}
	if !strings.HasPrefix(*ua, "antigravity/hub/"+AntigravityUserAgentVersion) {
		t.Fatalf("discovery User-Agent = %q, want the Antigravity Hub UA", *ua)
	}
	if calls.Load() != 1 {
		t.Fatalf("token endpoint calls = %d, want 1", calls.Load())
	}
	form, err := url.ParseQuery(string(*body))
	if err != nil {
		t.Fatalf("exchange body is not form-encoded: %v", err)
	}
	if form.Get("client_secret") != "test-secret" || form.Get("client_id") != AntigravityOAuthClientID ||
		form.Get("code_verifier") == "" || !strings.HasSuffix(form.Get("redirect_uri"), "/oauth-callback") {
		t.Fatalf("unexpected exchange form: %v", form)
	}
}

func TestAntigravityLoginStateMismatchDoesNotAbort(t *testing.T) {
	// Review 2026-12-21: a stray loopback hit with a wrong state
	// (stale tab, prefetch, another local process) is refused
	// with a 400 but must NOT abort the login — the real callback
	// still completes it, and only that callback is exchanged.
	var tokenCalls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		okAntigravityToken(w, r)
	})
	mux.HandleFunc("/v1internal:loadCodeAssist", okAntigravityAssist)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	openBrowser := func(authorizeURL string) error {
		u, err := url.Parse(authorizeURL)
		if err != nil {
			return err
		}
		redirect := u.Query().Get("redirect_uri")
		state := u.Query().Get("state")
		resp, err := http.Get(redirect + "?" + url.Values{"code": {"bogus"}, "state": {"wrong-state"}}.Encode())
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			return fmt.Errorf("mismatched callback status = %d, want 400", resp.StatusCode)
		}
		resp2, err := http.Get(redirect + "?" + url.Values{"code": {"auth-code-1"}, "state": {state}}.Encode())
		if err != nil {
			return err
		}
		resp2.Body.Close()
		return nil
	}
	doneCh := make(chan error, 1)
	go func() {
		result, err := RunAntigravitySubscriptionLogin(context.Background(), AntigravityLoginOptions{
			ClientSecret: "test-secret", OpenBrowser: openBrowser, TokenURL: srv.URL, CodeAssistBaseURL: srv.URL, ListenAddr: "127.0.0.1:0", Timeout: 10 * time.Second,
		})
		if err == nil {
			if result == nil || result.Token == nil || result.Token.AccessToken != "at-1" {
				err = fmt.Errorf("unexpected login result: %+v", result)
			}
		}
		doneCh <- err
	}()
	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("login after a stray hit: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("login did not complete after the correct callback")
	}
	if tokenCalls.Load() != 1 {
		t.Fatalf("token endpoint calls = %d, want exactly 1 (only the correct callback)", tokenCalls.Load())
	}
}

func TestAntigravityLoginRequiresClientSecret(t *testing.T) {
	_, err := RunAntigravitySubscriptionLogin(context.Background(), AntigravityLoginOptions{
		OpenBrowser: func(string) error { return nil },
	})
	if err == nil || !strings.Contains(err.Error(), "client secret is not configured") {
		t.Fatalf("err = %v, want the missing-secret error before any network step", err)
	}
}
