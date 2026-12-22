package providers

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Grok (xAI) subscription OAuth login (PX-12 gap 1, fifth vendor):
// the loopback authorization-code + PKCE flow the official
// grok-build CLI uses. Parameters verified 2026-12-20 against
// xAI's live OIDC discovery document and two independent
// open-source implementations (sub2api, CLIProxyAPI); see the
// design docs (pathway-params.md section 5, journey doc section
// 7.9). The client ID is the public installed-app constant shipped
// inside the official CLI, not a secret.
//
// Two Grok specifics: the registered redirect pins the 127.0.0.1
// host (not localhost), and the refresh token rotates on EVERY
// refresh, so a stale stored token is dead — the gateway refresher
// already persists rotated tokens back to the keychain. xAI also
// publishes an RFC 8628 device-code fallback; it is not built
// here (the loopback flow covers the desktop client).
const (
	GrokOAuthAuthorizeURL = "https://auth.x.ai/oauth2/authorize"
	GrokOAuthTokenURL     = "https://auth.x.ai/oauth2/token"
	GrokOAuthClientID     = "b1a00492-073a-47ea-816f-4c329264a828"
	GrokOAuthRedirectURI  = "http://127.0.0.1:56121/callback"
	GrokOAuthCallbackPort = 56121
	GrokOAuthScopes       = "openid profile email offline_access grok-cli:access api:access"

	// SubscriptionVendorGrok is the subscription_vendor stamp the
	// Grok login binding leaves on the channel.
	SubscriptionVendorGrok = "grok"
)

// GrokLoginOptions carries the injectable seams of the login flow.
// Zero values mean production defaults (port 56121, real token
// endpoint).
type GrokLoginOptions struct {
	// OpenBrowser opens the authorize URL in the user's browser (required).
	OpenBrowser func(url string) error
	// TokenURL overrides the token endpoint (tests).
	TokenURL string
	// HTTPClient overrides the exchange client (tests). Redirects
	// are never followed regardless: the request body carries the
	// code and verifier, and a 307/308 would replay them to
	// another host.
	HTTPClient *http.Client
	// ListenAddr overrides the callback listen address (tests use
	// "127.0.0.1:0"); the redirect URI is then derived from the
	// bound port.
	ListenAddr string
	// Timeout bounds the whole flow; default 5 minutes.
	Timeout time.Duration
}

// GrokAuthorizeURL builds the browser authorize URL for one login
// attempt. The referrer parameter attributes the flow to the
// grok-build client family, matching the official default.
func GrokAuthorizeURL(state, challenge, redirectURI string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", GrokOAuthClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", GrokOAuthScopes)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("referrer", "grok-build")
	return GrokOAuthAuthorizeURL + "?" + q.Encode()
}

type grokCallbackResult struct {
	code string
	err  error
}

// RunGrokSubscriptionLogin runs the full flow: start the loopback
// callback listener, open the authorize URL via opts.OpenBrowser,
// wait for the callback (state-verified), then exchange
// code+verifier for tokens. The caller persists the returned
// refresh token through the channel's keychain-backed save path;
// nothing here stores tokens, and errors never carry token
// plaintext.
func RunGrokSubscriptionLogin(ctx context.Context, opts GrokLoginOptions) (*OAuthTokenInfo, error) {
	if opts.OpenBrowser == nil {
		return nil, fmt.Errorf("grok login: no browser opener configured")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	verifier, challenge, err := GeneratePKCE()
	if err != nil {
		return nil, fmt.Errorf("grok login: generate PKCE: %w", err)
	}
	state, err := GenerateOAuthState()
	if err != nil {
		return nil, fmt.Errorf("grok login: generate state: %w", err)
	}

	listenAddr := opts.ListenAddr
	if listenAddr == "" {
		listenAddr = fmt.Sprintf("127.0.0.1:%d", GrokOAuthCallbackPort)
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, fmt.Errorf("grok login: cannot listen for the OAuth callback on %s (port %d may be in use, e.g. by the Grok CLI itself — close it and retry): %w", listenAddr, GrokOAuthCallbackPort, err)
	}
	defer ln.Close()
	redirectURI := GrokOAuthRedirectURI
	if opts.ListenAddr != "" {
		if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
			redirectURI = fmt.Sprintf("http://127.0.0.1:%d/callback", tcpAddr.Port)
		}
	}

	done := make(chan grokCallbackResult, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		// State first: a mismatched callback is not ours, never exchange.
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			// Not our callback (stale tab, browser prefetch, another
			// local process): refuse it, but keep waiting for the real
			// one instead of aborting the whole login.
			writeGrokCallbackPage(w, http.StatusBadRequest, false)
			return
		}
		if oauthErr := q.Get("error"); oauthErr != "" {
			writeGrokCallbackPage(w, http.StatusBadRequest, false)
			msg := "grok login: authorization was not completed"
			if isSafeOAuthErrorCode(oauthErr) {
				msg += " (" + oauthErr + ")"
			}
			select {
			case done <- grokCallbackResult{err: fmt.Errorf("%s", msg)}:
			default:
			}
			return
		}
		code := q.Get("code")
		if code == "" {
			writeGrokCallbackPage(w, http.StatusBadRequest, false)
			select {
			case done <- grokCallbackResult{err: fmt.Errorf("grok login: callback carried no authorization code")}:
			default:
			}
			return
		}
		writeGrokCallbackPage(w, http.StatusOK, true)
		select {
		case done <- grokCallbackResult{code: code}:
		default:
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(ln) }()
	defer server.Close()

	if err := opts.OpenBrowser(GrokAuthorizeURL(state, challenge, redirectURI)); err != nil {
		return nil, fmt.Errorf("grok login: open browser: %w", err)
	}

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("grok login: timed out waiting for the browser callback: %w", ctx.Err())
	case cb := <-done:
		if cb.err != nil {
			return nil, cb.err
		}
		return exchangeGrokCode(ctx, opts, cb.code, verifier, redirectURI)
	}
}

func writeGrokCallbackPage(w http.ResponseWriter, status int, ok bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if ok {
		fmt.Fprint(w, "<!doctype html><html><body style=\"font-family:sans-serif\"><h3>SeasAGI: Grok login received.</h3><p>You can close this tab and go back to the app.</p></body></html>")
		return
	}
	fmt.Fprint(w, "<!doctype html><html><body style=\"font-family:sans-serif\"><h3>SeasAGI: Grok login was not completed.</h3><p>You can close this tab and retry from the app.</p></body></html>")
}

// exchangeGrokCode swaps the authorization code for tokens. The
// body is form-encoded (xAI's token endpoint) and carries no
// client secret — this is a public installed-app client with PKCE.
// Refresh responses rotate the refresh token on every call; the
// refresher persists the rotated value.
func exchangeGrokCode(ctx context.Context, opts GrokLoginOptions, code, verifier, redirectURI string) (*OAuthTokenInfo, error) {
	tokenURL := opts.TokenURL
	if tokenURL == "" {
		tokenURL = GrokOAuthTokenURL
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {GrokOAuthClientID},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("grok login: build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	// Never follow redirects with the code/verifier in the body.
	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	resp, err := noRedirect.Do(req)
	if err != nil {
		return nil, fmt.Errorf("grok login: token endpoint request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("grok login: read token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, sanitizeOAuthError(resp.StatusCode, body)
	}
	var result struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		TokenType    string `json:"token_type"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("grok login: undecodable token response (HTTP %d)", resp.StatusCode)
	}
	if result.AccessToken == "" || result.RefreshToken == "" {
		return nil, fmt.Errorf("grok login: token response missing access_token or refresh_token")
	}
	info := &OAuthTokenInfo{
		AccessToken:   result.AccessToken,
		RefreshToken:  result.RefreshToken,
		ExpiresAt:     time.Now().Add(time.Duration(result.ExpiresIn) * time.Second),
		TokenType:     result.TokenType,
		LastRefreshAt: time.Now(),
	}
	if info.TokenType == "" {
		info.TokenType = "Bearer"
	}
	return info, nil
}
