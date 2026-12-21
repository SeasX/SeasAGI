package providers

// PX-16 iteration 18 (2026-12-20): Grok subscription login tests.
// The authorize-URL test pins the verified xAI parameters
// (127.0.0.1 redirect host, grok-cli/api scopes, referrer); the
// flow tests drive the loopback callback against a fake token
// endpoint, mirroring the Codex login tests.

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

func TestGrokAuthorizeURLParams(t *testing.T) {
	raw := GrokAuthorizeURL("state-123", "challenge-abc", GrokOAuthRedirectURI)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse authorize URL: %v", err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != GrokOAuthAuthorizeURL {
		t.Fatalf("authorize endpoint = %q, want %q", got, GrokOAuthAuthorizeURL)
	}
	q := u.Query()
	want := map[string]string{
		"response_type":         "code",
		"client_id":             GrokOAuthClientID,
		"redirect_uri":          "http://127.0.0.1:56121/callback",
		"scope":                 GrokOAuthScopes,
		"state":                 "state-123",
		"code_challenge":        "challenge-abc",
		"code_challenge_method": "S256",
		"referrer":              "grok-build",
	}
	for k, v := range want {
		if got := q.Get(k); got != v {
			t.Errorf("authorize param %s = %q, want %q", k, got, v)
		}
	}
	for _, scope := range []string{"grok-cli:access", "api:access", "offline_access"} {
		if !strings.Contains(q.Get("scope"), scope) {
			t.Errorf("scope %q missing %q", q.Get("scope"), scope)
		}
	}
}

// runGrokLoginAgainst drives the full flow with a fake token
// endpoint; the fake browser immediately hits the loopback callback
// with the query produced by callbackQuery(state).
func runGrokLoginAgainst(t *testing.T, tokenHandler http.HandlerFunc, callbackQuery func(state string) string) (*OAuthTokenInfo, error, *atomic.Int32, *[]byte, *string) {
	t.Helper()
	var tokenCalls atomic.Int32
	var capturedBody []byte
	var capturedContentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		capturedContentType = r.Header.Get("Content-Type")
		capturedBody, _ = io.ReadAll(r.Body)
		tokenHandler(w, r)
	}))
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
	info, err := RunGrokSubscriptionLogin(context.Background(), GrokLoginOptions{
		OpenBrowser: openBrowser,
		TokenURL:    srv.URL,
		ListenAddr:  "127.0.0.1:0",
		Timeout:     10 * time.Second,
	})
	return info, err, &tokenCalls, &capturedBody, &capturedContentType
}

func TestGrokLoginFullFlow(t *testing.T) {
	info, err, calls, body, contentType := runGrokLoginAgainst(t,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-1","expires_in":21600,"token_type":"Bearer"}`))
		},
		func(state string) string {
			return url.Values{"code": {"auth-code-1"}, "state": {state}}.Encode()
		})
	if err != nil {
		t.Fatalf("login flow: %v", err)
	}
	if info.AccessToken != "at-1" || info.RefreshToken != "rt-1" || info.TokenType != "Bearer" {
		t.Fatalf("unexpected token info: %+v", info)
	}
	if calls.Load() != 1 {
		t.Fatalf("token endpoint calls = %d, want 1", calls.Load())
	}
	if !strings.HasPrefix(*contentType, "application/x-www-form-urlencoded") {
		t.Fatalf("exchange Content-Type = %q, want form-encoded", *contentType)
	}
	form, err := url.ParseQuery(string(*body))
	if err != nil {
		t.Fatalf("exchange body is not form-encoded: %v (%s)", err, *body)
	}
	if form.Get("grant_type") != "authorization_code" || form.Get("code") != "auth-code-1" ||
		form.Get("client_id") != GrokOAuthClientID || form.Get("code_verifier") == "" ||
		!strings.HasPrefix(form.Get("redirect_uri"), "http://127.0.0.1:") ||
		!strings.HasSuffix(form.Get("redirect_uri"), "/callback") {
		t.Fatalf("unexpected exchange form: %v", form)
	}
	if form.Has("client_secret") {
		t.Fatalf("exchange form must not carry client_secret")
	}
}

func TestGrokLoginStateMismatchDoesNotAbort(t *testing.T) {
	// Review 2026-12-21: a stray loopback hit with a wrong state
	// (stale tab, prefetch, another local process) is refused
	// with a 400 but must NOT abort the login — the real callback
	// still completes it, and only that callback is exchanged.
	var tokenCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-1","expires_in":3600,"token_type":"Bearer"}`))
	}))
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
		info, err := RunGrokSubscriptionLogin(context.Background(), GrokLoginOptions{
			OpenBrowser: openBrowser, TokenURL: srv.URL, ListenAddr: "127.0.0.1:0", Timeout: 10 * time.Second,
		})
		if err == nil {
			if info == nil || info.AccessToken != "at-1" {
				err = fmt.Errorf("unexpected token info: %+v", info)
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
