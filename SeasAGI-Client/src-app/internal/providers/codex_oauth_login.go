package providers

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Codex subscription OAuth login (PX-12 gap 1, second vendor): the
// localhost-callback authorization-code + PKCE flow the official Codex
// CLI uses. Parameters verified 2026-12-20 against two independent
// open-source implementations (CLIProxyAPI, sub2api); see the design
// docs (pathway-params.md §2, journey doc §7.9). The client ID is the
// public installed-app constant shipped inside the official CLI, not a
// secret. Unlike Claude, the token exchange is form-encoded, and the
// authorize step carries two Codex-specific flags.
const (
	CodexOAuthAuthorizeURL = "https://auth.openai.com/oauth/authorize"
	CodexOAuthTokenURL     = "https://auth.openai.com/oauth/token"
	CodexOAuthClientID     = "app_EMoamEEZ73f0CkXaXp7hrann"
	CodexOAuthRedirectURI  = "http://localhost:1455/auth/callback"
	CodexOAuthCallbackPort = 1455
	CodexOAuthScopes       = "openid profile email offline_access"
)

// CodexLoginOptions carries the injectable seams of the login flow.
// Zero values mean production defaults (port 1455, real token endpoint).
type CodexLoginOptions struct {
	// OpenBrowser opens the authorize URL in the user's browser (required).
	OpenBrowser func(url string) error
	// TokenURL overrides the token endpoint (tests).
	TokenURL string
	// HTTPClient overrides the exchange client (tests). Redirects are
	// never followed regardless: the request body carries the code and
	// verifier, and a 307/308 would replay them to another host.
	HTTPClient *http.Client
	// ListenAddr overrides the callback listen address (tests use
	// "127.0.0.1:0"); the redirect URI is then derived from the bound port.
	ListenAddr string
	// Timeout bounds the whole flow; default 5 minutes.
	Timeout time.Duration
}

// CodexAuthorizeURL builds the browser authorize URL for one login attempt.
func CodexAuthorizeURL(state, challenge, redirectURI string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", CodexOAuthClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", CodexOAuthScopes)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("id_token_add_organizations", "true")
	q.Set("codex_cli_simplified_flow", "true")
	return CodexOAuthAuthorizeURL + "?" + q.Encode()
}

type codexCallbackResult struct {
	code string
	err  error
}

// RunCodexSubscriptionLogin runs the full flow: start the localhost
// callback listener, open the authorize URL via opts.OpenBrowser, wait
// for the callback (state-verified), then exchange code+verifier for
// tokens. The caller persists the returned refresh token through the
// channel's keychain-backed save path; nothing here stores tokens, and
// errors never carry token plaintext.
func RunCodexSubscriptionLogin(ctx context.Context, opts CodexLoginOptions) (*OAuthTokenInfo, error) {
	if opts.OpenBrowser == nil {
		return nil, fmt.Errorf("codex login: no browser opener configured")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	verifier, challenge, err := GeneratePKCE()
	if err != nil {
		return nil, fmt.Errorf("codex login: generate PKCE: %w", err)
	}
	state, err := GenerateOAuthState()
	if err != nil {
		return nil, fmt.Errorf("codex login: generate state: %w", err)
	}

	listenAddr := opts.ListenAddr
	if listenAddr == "" {
		listenAddr = fmt.Sprintf("127.0.0.1:%d", CodexOAuthCallbackPort)
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, fmt.Errorf("codex login: cannot listen for the OAuth callback on %s (port %d may be in use, e.g. by the Codex CLI itself — close it and retry): %w", listenAddr, CodexOAuthCallbackPort, err)
	}
	defer ln.Close()
	redirectURI := CodexOAuthRedirectURI
	if opts.ListenAddr != "" {
		if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
			redirectURI = fmt.Sprintf("http://localhost:%d/auth/callback", tcpAddr.Port)
		}
	}

	done := make(chan codexCallbackResult, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		// State first: a mismatched callback is not ours, never exchange.
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			// Not our callback (stale tab, browser prefetch, another
			// local process): refuse it, but keep waiting for the real
			// one instead of aborting the whole login.
			writeCodexCallbackPage(w, http.StatusBadRequest, false)
			return
		}
		if oauthErr := q.Get("error"); oauthErr != "" {
			writeCodexCallbackPage(w, http.StatusBadRequest, false)
			msg := "codex login: authorization was not completed"
			if isSafeOAuthErrorCode(oauthErr) {
				msg += " (" + oauthErr + ")"
			}
			select {
			case done <- codexCallbackResult{err: fmt.Errorf("%s", msg)}:
			default:
			}
			return
		}
		code := q.Get("code")
		if code == "" {
			writeCodexCallbackPage(w, http.StatusBadRequest, false)
			select {
			case done <- codexCallbackResult{err: fmt.Errorf("codex login: callback carried no authorization code")}:
			default:
			}
			return
		}
		writeCodexCallbackPage(w, http.StatusOK, true)
		select {
		case done <- codexCallbackResult{code: code}:
		default:
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(ln) }()
	defer server.Close()

	if err := opts.OpenBrowser(CodexAuthorizeURL(state, challenge, redirectURI)); err != nil {
		return nil, fmt.Errorf("codex login: open browser: %w", err)
	}

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("codex login: timed out waiting for the browser callback: %w", ctx.Err())
	case cb := <-done:
		if cb.err != nil {
			return nil, cb.err
		}
		return exchangeCodexCode(ctx, opts, cb.code, verifier, redirectURI)
	}
}

func writeCodexCallbackPage(w http.ResponseWriter, status int, ok bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if ok {
		fmt.Fprint(w, "<!doctype html><html><body style=\"font-family:sans-serif\"><h3>SeasAGI: Codex login received.</h3><p>You can close this tab and go back to the app.</p></body></html>")
		return
	}
	fmt.Fprint(w, "<!doctype html><html><body style=\"font-family:sans-serif\"><h3>SeasAGI: Codex login was not completed.</h3><p>You can close this tab and retry from the app.</p></body></html>")
}

// exchangeCodexCode swaps the authorization code for tokens. The body is
// form-encoded (OpenAI's token endpoint) and carries no client secret —
// this is a public installed-app client with PKCE. Refresh responses
// rotate the refresh token; the refresher persists the rotated value.
func exchangeCodexCode(ctx context.Context, opts CodexLoginOptions, code, verifier, redirectURI string) (*OAuthTokenInfo, error) {
	tokenURL := opts.TokenURL
	if tokenURL == "" {
		tokenURL = CodexOAuthTokenURL
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {CodexOAuthClientID},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("codex login: build token request: %w", err)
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
		return nil, fmt.Errorf("codex login: token endpoint request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("codex login: read token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, sanitizeOAuthError(resp.StatusCode, body)
	}
	var result struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		TokenType    string `json:"token_type"`
		IDToken      string `json:"id_token"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("codex login: undecodable token response (HTTP %d)", resp.StatusCode)
	}
	if result.AccessToken == "" || result.RefreshToken == "" {
		return nil, fmt.Errorf("codex login: token response missing access_token or refresh_token")
	}
	info := &OAuthTokenInfo{
		AccessToken:      result.AccessToken,
		RefreshToken:     result.RefreshToken,
		ExpiresAt:        time.Now().Add(time.Duration(result.ExpiresIn) * time.Second),
		TokenType:        result.TokenType,
		LastRefreshAt:    time.Now(),
		ChatGPTAccountID: extractCodexAccountID(result.IDToken),
	}
	if info.TokenType == "" {
		info.TokenType = "Bearer"
	}
	return info, nil
}

// extractCodexAccountID pulls chatgpt_account_id out of an OpenAI
// id_token's auth claim (https://api.openai.com/auth). Best-effort:
// the signature is not verified because the token arrived directly
// from the token endpoint over TLS and the value is only echoed
// back to the same vendor as a routing header. Any malformed input
// yields "" and the header is simply omitted.
func extractCodexAccountID(idToken string) string {
	parts := strings.Split(strings.TrimSpace(idToken), ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		// Tolerate padded encodings from non-conforming issuers.
		payload, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return ""
		}
	}
	var claims struct {
		Auth struct {
			ChatGPTAccountID string `json:"chatgpt_account_id"`
		} `json:"https://api.openai.com/auth"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}
	return strings.TrimSpace(claims.Auth.ChatGPTAccountID)
}
