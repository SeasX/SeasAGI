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

func TestCodexAuthorizeURLParams(t *testing.T) {
	raw := CodexAuthorizeURL("state-123", "challenge-abc", CodexOAuthRedirectURI)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse authorize URL: %v", err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != CodexOAuthAuthorizeURL {
		t.Fatalf("authorize endpoint = %q, want %q", got, CodexOAuthAuthorizeURL)
	}
	q := u.Query()
	want := map[string]string{
		"response_type":              "code",
		"client_id":                  CodexOAuthClientID,
		"redirect_uri":               "http://localhost:1455/auth/callback",
		"scope":                      CodexOAuthScopes,
		"state":                      "state-123",
		"code_challenge":             "challenge-abc",
		"code_challenge_method":      "S256",
		"id_token_add_organizations": "true",
		"codex_cli_simplified_flow":  "true",
	}
	for k, v := range want {
		if got := q.Get(k); got != v {
			t.Errorf("authorize param %s = %q, want %q", k, got, v)
		}
	}
}

// runCodexLoginAgainst drives the full flow with a fake token endpoint;
// the fake browser immediately hits the loopback callback with the query
// produced by callbackQuery(state).
func runCodexLoginAgainst(t *testing.T, tokenHandler http.HandlerFunc, callbackQuery func(state string) string) (*OAuthTokenInfo, error, *atomic.Int32, *[]byte, *string) {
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
	info, err := RunCodexSubscriptionLogin(context.Background(), CodexLoginOptions{
		OpenBrowser: openBrowser,
		TokenURL:    srv.URL,
		ListenAddr:  "127.0.0.1:0",
		Timeout:     10 * time.Second,
	})
	return info, err, &tokenCalls, &capturedBody, &capturedContentType
}

func TestCodexLoginFullFlow(t *testing.T) {
	info, err, calls, body, contentType := runCodexLoginAgainst(t,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-1","expires_in":3600,"token_type":"Bearer"}`))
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
	// Codex's exchange is form-encoded (unlike Claude's JSON).
	if !strings.HasPrefix(*contentType, "application/x-www-form-urlencoded") {
		t.Fatalf("exchange Content-Type = %q, want form-encoded", *contentType)
	}
	form, err := url.ParseQuery(string(*body))
	if err != nil {
		t.Fatalf("exchange body is not form-encoded: %v (%s)", err, *body)
	}
	if form.Get("grant_type") != "authorization_code" || form.Get("code") != "auth-code-1" ||
		form.Get("client_id") != CodexOAuthClientID || form.Get("code_verifier") == "" ||
		!strings.HasPrefix(form.Get("redirect_uri"), "http://localhost:") ||
		!strings.HasSuffix(form.Get("redirect_uri"), "/auth/callback") {
		t.Fatalf("unexpected exchange form: %v", form)
	}
	if form.Has("client_secret") {
		t.Fatalf("exchange form must not carry client_secret")
	}
}

func TestCodexLoginStateMismatchDoesNotAbort(t *testing.T) {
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
		info, err := RunCodexSubscriptionLogin(context.Background(), CodexLoginOptions{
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

func TestCodexLoginTokenErrorSanitized(t *testing.T) {
	_, err, _, _, _ := runCodexLoginAgainst(t,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"echo rt-1 here"}`))
		},
		func(state string) string {
			return url.Values{"code": {"auth-code-1"}, "state": {state}}.Encode()
		})
	if err == nil || !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("err = %v, want sanitized 400 invalid_grant", err)
	}
	if strings.Contains(err.Error(), "rt-1") {
		t.Fatalf("error leaked response body material: %v", err)
	}
}
