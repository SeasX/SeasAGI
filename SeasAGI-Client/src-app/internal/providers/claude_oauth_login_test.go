package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClaudeAuthorizeURLParams(t *testing.T) {
	raw := ClaudeAuthorizeURL("state-123", "challenge-abc", ClaudeOAuthRedirectURI)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse authorize URL: %v", err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != ClaudeOAuthAuthorizeURL {
		t.Fatalf("authorize endpoint = %q, want %q", got, ClaudeOAuthAuthorizeURL)
	}
	q := u.Query()
	want := map[string]string{
		"response_type":         "code",
		"client_id":             ClaudeOAuthClientID,
		"redirect_uri":          "http://localhost:54545/callback",
		"scope":                 ClaudeOAuthAuthorizeScopes,
		"state":                 "state-123",
		"code_challenge":        "challenge-abc",
		"code_challenge_method": "S256",
	}
	for k, v := range want {
		if got := q.Get(k); got != v {
			t.Errorf("authorize param %s = %q, want %q", k, got, v)
		}
	}
	// code=true belongs to the hosted code-copy variant, not this one.
	if q.Has("code") {
		t.Errorf("localhost-callback authorize URL must not carry code=true")
	}
}

func TestPKCEChallengeRFC7636Vector(t *testing.T) {
	// RFC 7636 appendix B test vector.
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	want := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if got := PKCEChallenge(verifier); got != want {
		t.Fatalf("PKCEChallenge = %q, want %q", got, want)
	}
	v, c, err := GeneratePKCE()
	if err != nil {
		t.Fatalf("GeneratePKCE: %v", err)
	}
	if len(v) < 43 || PKCEChallenge(v) != c {
		t.Fatalf("generated PKCE pair inconsistent: verifier len %d", len(v))
	}
}

// runClaudeLoginAgainst drives the full flow with a fake token endpoint;
// the fake browser immediately hits the loopback callback with the query
// produced by callbackQuery(state).
func runClaudeLoginAgainst(t *testing.T, tokenHandler http.HandlerFunc, callbackQuery func(state string) string) (*OAuthTokenInfo, error, *atomic.Int32, *[]byte, *string) {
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
	info, err := RunClaudeSubscriptionLogin(context.Background(), ClaudeLoginOptions{
		OpenBrowser: openBrowser,
		TokenURL:    srv.URL,
		ListenAddr:  "127.0.0.1:0",
		Timeout:     10 * time.Second,
	})
	return info, err, &tokenCalls, &capturedBody, &capturedContentType
}

func TestClaudeLoginFullFlow(t *testing.T) {
	info, err, calls, body, contentType := runClaudeLoginAgainst(t,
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
	if *contentType != "application/json" {
		t.Fatalf("exchange Content-Type = %q, want application/json", *contentType)
	}
	var payload map[string]string
	if err := json.Unmarshal(*body, &payload); err != nil {
		t.Fatalf("exchange body is not JSON: %v (%s)", err, *body)
	}
	if payload["grant_type"] != "authorization_code" || payload["code"] != "auth-code-1" ||
		payload["client_id"] != ClaudeOAuthClientID || payload["code_verifier"] == "" ||
		!strings.HasPrefix(payload["redirect_uri"], "http://localhost:") ||
		!strings.HasSuffix(payload["redirect_uri"], "/callback") {
		t.Fatalf("unexpected exchange payload: %v", payload)
	}
	if _, ok := payload["client_secret"]; ok {
		t.Fatalf("exchange payload must not carry client_secret")
	}
}

func TestClaudeLoginStateMismatchDoesNotAbort(t *testing.T) {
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
		info, err := RunClaudeSubscriptionLogin(context.Background(), ClaudeLoginOptions{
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

func TestClaudeLoginErrorParam(t *testing.T) {
	_, err, calls, _, _ := runClaudeLoginAgainst(t,
		func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"access_token":"at","refresh_token":"rt","expires_in":60}`))
		},
		func(state string) string {
			return url.Values{"error": {"access_denied"}, "state": {state}}.Encode()
		})
	if err == nil || !strings.Contains(err.Error(), "access_denied") {
		t.Fatalf("want access_denied error, got %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("token endpoint must not be called on error callback, got %d calls", calls.Load())
	}
}

func TestClaudeLoginUpstreamErrorDoesNotLeak(t *testing.T) {
	_, err, _, _, _ := runClaudeLoginAgainst(t,
		func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"refresh_token=SECRET-MATERIAL-XYZ code=SECRET-CODE"}`))
		},
		func(state string) string {
			return url.Values{"code": {"auth-code-1"}, "state": {state}}.Encode()
		})
	if err == nil {
		t.Fatal("want upstream error")
	}
	if !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("error should carry the OAuth error code, got %v", err)
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("error leaked upstream material: %v", err)
	}
}

func TestClaudeLoginPortBusy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	opened := false
	_, err = RunClaudeSubscriptionLogin(context.Background(), ClaudeLoginOptions{
		OpenBrowser: func(string) error { opened = true; return nil },
		ListenAddr:  ln.Addr().String(),
		Timeout:     5 * time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "may be in use") {
		t.Fatalf("want port-in-use error, got %v", err)
	}
	if opened {
		t.Fatal("browser must not open when the callback port is busy")
	}
}

// rewriteTransport sends requests to a test server while keeping the
// original URL host visible to the code under test (Claude endpoint
// detection is host-based).
type rewriteTransport struct{ target *url.URL }

func (rt rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = rt.target.Scheme
	clone.URL.Host = rt.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

func TestClaudeRefreshUsesJSONWithAPIScopes(t *testing.T) {
	var capturedBody []byte
	var capturedContentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedContentType = r.Header.Get("Content-Type")
		capturedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-2","refresh_token":"rt-2","expires_in":3600,"token_type":"Bearer"}`))
	}))
	defer srv.Close()
	target, _ := url.Parse(srv.URL)

	refresher := NewOAuthTokenRefresher(time.Minute)
	refresher.httpClient = &http.Client{Transport: rewriteTransport{target: target}}
	info, err := refresher.exchangeRefreshToken("rt-1", ClaudeOAuthClientID, "must-not-be-sent", ClaudeOAuthTokenURL)
	if err != nil {
		t.Fatalf("claude refresh: %v", err)
	}
	if info.AccessToken != "at-2" || info.RefreshToken != "rt-2" {
		t.Fatalf("unexpected refresh result: %+v", info)
	}
	if capturedContentType != "application/json" {
		t.Fatalf("refresh Content-Type = %q, want application/json", capturedContentType)
	}
	var payload map[string]string
	if err := json.Unmarshal(capturedBody, &payload); err != nil {
		t.Fatalf("refresh body is not JSON: %v (%s)", err, capturedBody)
	}
	if payload["grant_type"] != "refresh_token" || payload["refresh_token"] != "rt-1" ||
		payload["client_id"] != ClaudeOAuthClientID || payload["scope"] != ClaudeOAuthAPIScopes {
		t.Fatalf("unexpected claude refresh payload: %v", payload)
	}
	if strings.Contains(payload["scope"], "org:create_api_key") {
		t.Fatalf("refresh scope must drop org:create_api_key: %q", payload["scope"])
	}
	if _, ok := payload["client_secret"]; ok {
		t.Fatalf("claude refresh payload must not carry client_secret")
	}
}

func TestNonClaudeRefreshStaysFormEncoded(t *testing.T) {
	var capturedBody []byte
	var capturedContentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedContentType = r.Header.Get("Content-Type")
		capturedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-3","expires_in":3600}`))
	}))
	defer srv.Close()

	refresher := NewOAuthTokenRefresher(time.Minute)
	info, err := refresher.exchangeRefreshToken("rt-1", "cid", "secret", srv.URL+"/oauth/token")
	if err != nil {
		t.Fatalf("form refresh: %v", err)
	}
	if info.AccessToken != "at-3" || info.RefreshToken != "rt-1" {
		t.Fatalf("unexpected refresh result: %+v", info)
	}
	if capturedContentType != "application/x-www-form-urlencoded" {
		t.Fatalf("refresh Content-Type = %q, want form encoding", capturedContentType)
	}
	form, err := url.ParseQuery(string(capturedBody))
	if err != nil {
		t.Fatalf("refresh body is not form-encoded: %v", err)
	}
	if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "rt-1" ||
		form.Get("client_id") != "cid" || form.Get("client_secret") != "secret" {
		t.Fatalf("unexpected form refresh payload: %v", form)
	}
}
