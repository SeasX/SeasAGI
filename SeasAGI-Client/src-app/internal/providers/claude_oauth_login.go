package providers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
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

// Claude subscription OAuth login (PX-12 gap 1, first vendor): the
// localhost-callback authorization-code + PKCE flow the official Claude
// Code CLI uses. Parameters verified 2026-12-20 against two independent
// open-source implementations (CLIProxyAPI, sub2api); see the design docs
// (pathway-params.md §1, journey doc §7.9). The client ID is the public
// installed-app constant shipped inside the official CLI, not a secret.
// The hosted code-copy variant (claude.com authorize host, code=true) is
// a different shape and is deliberately not used here.
const (
	ClaudeOAuthAuthorizeURL = "https://claude.ai/oauth/authorize"
	ClaudeOAuthTokenURL     = "https://platform.claude.com/v1/oauth/token"
	ClaudeOAuthClientID     = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	ClaudeOAuthRedirectURI  = "http://localhost:54545/callback"
	ClaudeOAuthCallbackPort = 54545
	// Authorize-time scopes include org:create_api_key; API/refresh calls
	// use the same list without it (not supported outside the browser step).
	ClaudeOAuthAuthorizeScopes = "org:create_api_key user:profile user:inference user:sessions:claude_code user:mcp_servers user:file_upload"
	ClaudeOAuthAPIScopes       = "user:profile user:inference user:sessions:claude_code user:mcp_servers user:file_upload"
)

// ClaudeLoginOptions carries the injectable seams of the login flow.
// Zero values mean production defaults (port 54545, real token endpoint).
type ClaudeLoginOptions struct {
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

func randomBase64URL(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// GeneratePKCE returns a fresh PKCE verifier and its S256 challenge.
func GeneratePKCE() (verifier, challenge string, err error) {
	verifier, err = randomBase64URL(32)
	if err != nil {
		return "", "", err
	}
	return verifier, PKCEChallenge(verifier), nil
}

// PKCEChallenge computes the S256 challenge for a verifier (RFC 7636).
func PKCEChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// GenerateOAuthState returns a fresh random OAuth state value.
func GenerateOAuthState() (string, error) {
	return randomBase64URL(32)
}

// ClaudeAuthorizeURL builds the browser authorize URL for one login attempt.
func ClaudeAuthorizeURL(state, challenge, redirectURI string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", ClaudeOAuthClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", ClaudeOAuthAuthorizeScopes)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	return ClaudeOAuthAuthorizeURL + "?" + q.Encode()
}

// sanitizeOAuthError renders an upstream token-endpoint error without any
// token material: only the HTTP status and, when it looks like a plain
// OAuth error code, the error field. Descriptions and raw bodies are
// dropped on purpose — they can echo submitted credentials.
func sanitizeOAuthError(status int, body []byte) error {
	var payload struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &payload); err == nil && isSafeOAuthErrorCode(payload.Error) {
		return fmt.Errorf("token endpoint returned %d: %s", status, payload.Error)
	}
	return fmt.Errorf("token endpoint returned %d", status)
}

func isSafeOAuthErrorCode(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == '.':
		default:
			return false
		}
	}
	return true
}

// isClaudeTokenURL reports whether the endpoint is Claude's platform token
// endpoint, whose exchange/refresh bodies are JSON, not form-encoded.
func isClaudeTokenURL(tokenURL string) bool {
	u, err := url.Parse(strings.TrimSpace(tokenURL))
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, "platform.claude.com") && strings.TrimRight(u.Path, "/") == "/v1/oauth/token"
}

type claudeCallbackResult struct {
	code string
	err  error
}

// RunClaudeSubscriptionLogin runs the full flow: start the localhost
// callback listener, open the authorize URL via opts.OpenBrowser, wait
// for the callback (state-verified), then exchange code+verifier for
// tokens. The caller persists the returned refresh token through the
// channel's keychain-backed save path; nothing here stores tokens, and
// errors never carry token plaintext.
func RunClaudeSubscriptionLogin(ctx context.Context, opts ClaudeLoginOptions) (*OAuthTokenInfo, error) {
	if opts.OpenBrowser == nil {
		return nil, fmt.Errorf("claude login: no browser opener configured")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	verifier, challenge, err := GeneratePKCE()
	if err != nil {
		return nil, fmt.Errorf("claude login: generate PKCE: %w", err)
	}
	state, err := GenerateOAuthState()
	if err != nil {
		return nil, fmt.Errorf("claude login: generate state: %w", err)
	}

	listenAddr := opts.ListenAddr
	if listenAddr == "" {
		listenAddr = fmt.Sprintf("127.0.0.1:%d", ClaudeOAuthCallbackPort)
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, fmt.Errorf("claude login: cannot listen for the OAuth callback on %s (port %d may be in use, e.g. by Claude Code itself — close it and retry): %w", listenAddr, ClaudeOAuthCallbackPort, err)
	}
	defer ln.Close()
	redirectURI := ClaudeOAuthRedirectURI
	if opts.ListenAddr != "" {
		if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
			redirectURI = fmt.Sprintf("http://localhost:%d/callback", tcpAddr.Port)
		}
	}

	done := make(chan claudeCallbackResult, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		// State first: a mismatched callback is not ours, never exchange.
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			// Not our callback (stale tab, browser prefetch, another
			// local process): refuse it, but keep waiting for the real
			// one instead of aborting the whole login.
			writeClaudeCallbackPage(w, http.StatusBadRequest, false)
			return
		}
		if oauthErr := q.Get("error"); oauthErr != "" {
			writeClaudeCallbackPage(w, http.StatusBadRequest, false)
			msg := "claude login: authorization was not completed"
			if isSafeOAuthErrorCode(oauthErr) {
				msg += " (" + oauthErr + ")"
			}
			select {
			case done <- claudeCallbackResult{err: fmt.Errorf("%s", msg)}:
			default:
			}
			return
		}
		code := q.Get("code")
		if code == "" {
			writeClaudeCallbackPage(w, http.StatusBadRequest, false)
			select {
			case done <- claudeCallbackResult{err: fmt.Errorf("claude login: callback carried no authorization code")}:
			default:
			}
			return
		}
		writeClaudeCallbackPage(w, http.StatusOK, true)
		select {
		case done <- claudeCallbackResult{code: code}:
		default:
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(ln) }()
	defer server.Close()

	if err := opts.OpenBrowser(ClaudeAuthorizeURL(state, challenge, redirectURI)); err != nil {
		return nil, fmt.Errorf("claude login: open browser: %w", err)
	}

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("claude login: timed out waiting for the browser callback: %w", ctx.Err())
	case cb := <-done:
		if cb.err != nil {
			return nil, cb.err
		}
		return exchangeClaudeCode(ctx, opts, cb.code, verifier, state, redirectURI)
	}
}

func writeClaudeCallbackPage(w http.ResponseWriter, status int, ok bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if ok {
		fmt.Fprint(w, "<!doctype html><html><body style=\"font-family:sans-serif\"><h3>SeasAGI: Claude login received.</h3><p>You can close this tab and go back to the app.</p></body></html>")
		return
	}
	fmt.Fprint(w, "<!doctype html><html><body style=\"font-family:sans-serif\"><h3>SeasAGI: Claude login was not completed.</h3><p>You can close this tab and retry from the app.</p></body></html>")
}

// exchangeClaudeCode swaps the authorization code for tokens. The body is
// JSON (Claude's endpoint does not take form encoding) and carries no
// client secret — this is a public installed-app client with PKCE.
func exchangeClaudeCode(ctx context.Context, opts ClaudeLoginOptions, code, verifier, state, redirectURI string) (*OAuthTokenInfo, error) {
	tokenURL := opts.TokenURL
	if tokenURL == "" {
		tokenURL = ClaudeOAuthTokenURL
	}
	payload := map[string]string{
		"grant_type":    "authorization_code",
		"code":          code,
		"redirect_uri":  redirectURI,
		"client_id":     ClaudeOAuthClientID,
		"code_verifier": verifier,
		"state":         state,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("claude login: build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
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
		return nil, fmt.Errorf("claude login: token endpoint request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("claude login: read token response: %w", err)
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
		return nil, fmt.Errorf("claude login: undecodable token response (HTTP %d)", resp.StatusCode)
	}
	if result.AccessToken == "" || result.RefreshToken == "" {
		return nil, fmt.Errorf("claude login: token response missing access_token or refresh_token")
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
