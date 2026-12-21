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

func TestGeminiAuthorizeURLParams(t *testing.T) {
	raw := GeminiAuthorizeURL("state-123", "challenge-abc", GeminiOAuthRedirectURI)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse authorize URL: %v", err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != GeminiOAuthAuthorizeURL {
		t.Fatalf("authorize endpoint = %q, want %q", got, GeminiOAuthAuthorizeURL)
	}
	q := u.Query()
	want := map[string]string{
		"response_type":         "code",
		"client_id":             GeminiOAuthClientID,
		"redirect_uri":          "http://localhost:8085/oauth2callback",
		"scope":                 GeminiOAuthScopes,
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
	if q.Has("client_secret") {
		t.Errorf("authorize URL must never carry the client secret")
	}
}

// runGeminiLoginAgainst drives the full flow with fake token and Code
// Assist endpoints on one test server (token at /, discovery at
// /v1internal:loadCodeAssist).
func runGeminiLoginAgainst(t *testing.T, tokenHandler, assistHandler http.HandlerFunc, callbackQuery func(state string) string) (*GeminiLoginResult, error, *atomic.Int32, *[]byte) {
	t.Helper()
	return runGeminiLoginAgainstMode(t, GeminiModeCodeAssist, tokenHandler, assistHandler, callbackQuery)
}

func runGeminiLoginAgainstMode(t *testing.T, mode string, tokenHandler, assistHandler http.HandlerFunc, callbackQuery func(state string) string) (*GeminiLoginResult, error, *atomic.Int32, *[]byte) {
	t.Helper()
	var tokenCalls atomic.Int32
	var capturedBody []byte
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		capturedBody, _ = io.ReadAll(r.Body)
		tokenHandler(w, r)
	})
	mux.HandleFunc("/v1internal:loadCodeAssist", assistHandler)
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
	result, err := RunGeminiSubscriptionLogin(context.Background(), GeminiLoginOptions{
		Mode:              mode,
		OpenBrowser:       openBrowser,
		ClientSecret:      "test-secret",
		TokenURL:          srv.URL,
		CodeAssistBaseURL: srv.URL,
		ListenAddr:        "127.0.0.1:0",
		Timeout:           10 * time.Second,
	})
	return result, err, &tokenCalls, &capturedBody
}

func okGeminiToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-1","expires_in":3600,"token_type":"Bearer"}`))
}

func okGeminiAssist(w http.ResponseWriter, r *http.Request) {
	if got := r.Header.Get("Authorization"); got != "Bearer at-1" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"cloudaicompanionProject":"proj-123","currentTier":{"id":"free-tier"}}`))
}

func TestGeminiLoginFullFlowWithProjectDiscovery(t *testing.T) {
	result, err, calls, body := runGeminiLoginAgainst(t, okGeminiToken, okGeminiAssist,
		func(state string) string {
			return url.Values{"code": {"auth-code-1"}, "state": {state}}.Encode()
		})
	if err != nil {
		t.Fatalf("login flow: %v", err)
	}
	if result.Token.AccessToken != "at-1" || result.Token.RefreshToken != "rt-1" {
		t.Fatalf("unexpected token info: %+v", result.Token)
	}
	if result.ProjectID != "proj-123" || result.TierID != "free-tier" || result.DiscoveryErr != nil {
		t.Fatalf("discovery = project %q tier %q err %v, want proj-123/free-tier/nil", result.ProjectID, result.TierID, result.DiscoveryErr)
	}
	if calls.Load() != 1 {
		t.Fatalf("token endpoint calls = %d, want 1", calls.Load())
	}
	form, err := url.ParseQuery(string(*body))
	if err != nil {
		t.Fatalf("exchange body is not form-encoded: %v", err)
	}
	// Google requires the client secret at the token endpoint (unlike
	// Claude/Codex public clients).
	if form.Get("client_secret") != "test-secret" {
		t.Fatalf("exchange form client_secret = %q, want the configured secret", form.Get("client_secret"))
	}
	if form.Get("grant_type") != "authorization_code" || form.Get("code") != "auth-code-1" ||
		form.Get("client_id") != GeminiOAuthClientID || form.Get("code_verifier") == "" ||
		!strings.HasSuffix(form.Get("redirect_uri"), "/oauth2callback") {
		t.Fatalf("unexpected exchange form: %v", form)
	}
}

func TestGeminiLoginDiscoveryFailureDoesNotBlock(t *testing.T) {
	result, err, _, _ := runGeminiLoginAgainst(t, okGeminiToken,
		func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) },
		func(state string) string {
			return url.Values{"code": {"auth-code-1"}, "state": {state}}.Encode()
		})
	if err != nil {
		t.Fatalf("login must succeed despite discovery failure: %v", err)
	}
	if result.ProjectID != "" || result.DiscoveryErr == nil {
		t.Fatalf("discovery = project %q err %v, want empty project + recorded error", result.ProjectID, result.DiscoveryErr)
	}
}

func TestGeminiLoginStateMismatchDoesNotAbort(t *testing.T) {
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
		result, err := RunGeminiSubscriptionLogin(context.Background(), GeminiLoginOptions{
			Mode: GeminiModeGoogleOne, ClientSecret: "test-secret", OpenBrowser: openBrowser, TokenURL: srv.URL, ListenAddr: "127.0.0.1:0", Timeout: 10 * time.Second,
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

func TestGeminiLoginGoogleOneSkipsDiscovery(t *testing.T) {
	var assistCalls atomic.Int32
	result, err, _, _ := runGeminiLoginAgainstMode(t, GeminiModeGoogleOne, okGeminiToken,
		func(w http.ResponseWriter, r *http.Request) {
			assistCalls.Add(1)
			okGeminiAssist(w, r)
		},
		func(state string) string {
			return url.Values{"code": {"auth-code-1"}, "state": {state}}.Encode()
		})
	if err != nil {
		t.Fatalf("login flow: %v", err)
	}
	if result.Token.RefreshToken != "rt-1" {
		t.Fatalf("unexpected token info: %+v", result.Token)
	}
	if assistCalls.Load() != 0 {
		t.Fatalf("loadCodeAssist called %d times in google_one mode, want 0", assistCalls.Load())
	}
	if result.ProjectID != "" || result.DiscoveryErr != nil {
		t.Fatalf("google_one result = project %q err %v, want empty/nil", result.ProjectID, result.DiscoveryErr)
	}
}

func TestGeminiLoginRequiresClientSecret(t *testing.T) {
	_, err := RunGeminiSubscriptionLogin(context.Background(), GeminiLoginOptions{
		OpenBrowser: func(string) error { return nil },
	})
	if err == nil || !strings.Contains(err.Error(), "client secret is not configured") {
		t.Fatalf("err = %v, want the missing-secret error before any network step", err)
	}
}
