package providers

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"
)

// Antigravity subscription OAuth login (PX-12 gap 1, fourth vendor):
// the localhost-callback authorization-code + PKCE flow the Antigravity
// desktop app uses. Parameters verified 2026-12-20 against CLIProxyAPI
// (the desktop-profile source: constants pinned in its
// internal/auth/antigravity, CallbackPort 51121) cross-checked with
// sub2api and three independent write-ups; see pathway-params.md §4
// and journey doc §7.9.
//
// The redirect conflict is resolved: sub2api's
// http://localhost:8085/callback is that server product's copy-paste
// landing (its own comment says the user copies the code by hand),
// NOT the desktop client's registered loopback. A desktop client that
// really listens uses http://localhost:51121/oauth-callback.
//
// Like Gemini, the token endpoint requires the client secret for this
// installed-app client; the caller supplies it (channel config /
// environment), never hardcoded here. The Code Assist project is
// required by the Antigravity backend, so discovery runs after every
// login — still best-effort: a failure is recorded, never blocks.
const (
	AntigravityOAuthAuthorizeURL = "https://accounts.google.com/o/oauth2/v2/auth"
	AntigravityOAuthTokenURL     = "https://oauth2.googleapis.com/token"
	AntigravityOAuthClientID     = "1071006060591-tmhssin2h21lcre235vtolojh4g403ep.apps.googleusercontent.com"
	AntigravityOAuthRedirectURI  = "http://localhost:51121/oauth-callback"
	AntigravityOAuthCallbackPort = 51121
	// Six scopes per the desktop-client profile (CLIProxyAPI), which
	// includes aicode; sub2api's five-scope list omits it.
	AntigravityOAuthScopes = "https://www.googleapis.com/auth/cloud-platform https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/userinfo.profile https://www.googleapis.com/auth/aicode https://www.googleapis.com/auth/cclog https://www.googleapis.com/auth/experimentsandconfigs"
	// AntigravityCodeAssistBaseURL is the production Code Assist host.
	AntigravityCodeAssistBaseURL = "https://cloudcode-pa.googleapis.com"
	// AntigravityUserAgentVersion is the Antigravity Hub version the
	// Code Assist discovery call presents; the backend keys behaviour
	// off it. Bump when the real app does.
	AntigravityUserAgentVersion = "2.23.0"
)

// AntigravityLoginOptions carries the injectable seams of the login flow.
type AntigravityLoginOptions struct {
	// OpenBrowser opens the authorize URL in the user's browser (required).
	OpenBrowser func(url string) error
	// ClientSecret is the installed-app client secret (required by
	// Google's token endpoint for this client). Supplied by the caller
	// (channel config / environment), never hardcoded.
	ClientSecret string
	// TokenURL overrides the token endpoint (tests).
	TokenURL string
	// CodeAssistBaseURL overrides the Code Assist backend (tests).
	CodeAssistBaseURL string
	// HTTPClient overrides the HTTP client (tests). Redirects are never
	// followed on the token request regardless.
	HTTPClient *http.Client
	// ListenAddr overrides the callback listen address (tests use
	// "127.0.0.1:0"); the redirect URI is then derived from the bound port.
	ListenAddr string
	// Timeout bounds the whole flow; default 5 minutes.
	Timeout time.Duration
}

// AntigravityLoginResult extends the token pair with the Code Assist
// discovery outcome (see GeminiLoginResult for the same contract).
type AntigravityLoginResult struct {
	Token        *OAuthTokenInfo
	ProjectID    string
	TierID       string
	DiscoveryErr error
}

// AntigravityAuthorizeURL builds the browser authorize URL for one attempt.
func AntigravityAuthorizeURL(state, challenge, redirectURI string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", AntigravityOAuthClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", AntigravityOAuthScopes)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	return AntigravityOAuthAuthorizeURL + "?" + q.Encode()
}

// AntigravityUserAgent renders the Hub user agent the Code Assist
// backend expects, with this machine's platform segment.
func AntigravityUserAgent() string {
	return fmt.Sprintf("antigravity/hub/%s %s/%s", AntigravityUserAgentVersion, runtime.GOOS, runtime.GOARCH)
}

type antigravityCallbackResult struct {
	code string
	err  error
}

// RunAntigravitySubscriptionLogin runs the full flow: localhost
// callback listener, browser authorize (state-verified), form exchange
// with the client secret, then Code Assist project discovery
// (best-effort). The caller persists the refresh token through the
// channel's keychain-backed save path; errors never carry token
// plaintext or the client secret.
func RunAntigravitySubscriptionLogin(ctx context.Context, opts AntigravityLoginOptions) (*AntigravityLoginResult, error) {
	if opts.OpenBrowser == nil {
		return nil, fmt.Errorf("antigravity login: no browser opener configured")
	}
	if strings.TrimSpace(opts.ClientSecret) == "" {
		return nil, fmt.Errorf("antigravity login: client secret is not configured")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	verifier, challenge, err := GeneratePKCE()
	if err != nil {
		return nil, fmt.Errorf("antigravity login: generate PKCE: %w", err)
	}
	state, err := GenerateOAuthState()
	if err != nil {
		return nil, fmt.Errorf("antigravity login: generate state: %w", err)
	}

	listenAddr := opts.ListenAddr
	if listenAddr == "" {
		listenAddr = fmt.Sprintf("127.0.0.1:%d", AntigravityOAuthCallbackPort)
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, fmt.Errorf("antigravity login: cannot listen for the OAuth callback on %s (port %d may be in use, e.g. by the Antigravity app itself — close it and retry): %w", listenAddr, AntigravityOAuthCallbackPort, err)
	}
	defer ln.Close()
	redirectURI := AntigravityOAuthRedirectURI
	if opts.ListenAddr != "" {
		if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
			redirectURI = fmt.Sprintf("http://localhost:%d/oauth-callback", tcpAddr.Port)
		}
	}

	done := make(chan antigravityCallbackResult, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth-callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		// State first: a mismatched callback is not ours, never exchange.
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			// Not our callback (stale tab, browser prefetch, another
			// local process): refuse it, but keep waiting for the real
			// one instead of aborting the whole login.
			writeAntigravityCallbackPage(w, http.StatusBadRequest, false)
			return
		}
		if oauthErr := q.Get("error"); oauthErr != "" {
			writeAntigravityCallbackPage(w, http.StatusBadRequest, false)
			msg := "antigravity login: authorization was not completed"
			if isSafeOAuthErrorCode(oauthErr) {
				msg += " (" + oauthErr + ")"
			}
			select {
			case done <- antigravityCallbackResult{err: fmt.Errorf("%s", msg)}:
			default:
			}
			return
		}
		code := q.Get("code")
		if code == "" {
			writeAntigravityCallbackPage(w, http.StatusBadRequest, false)
			select {
			case done <- antigravityCallbackResult{err: fmt.Errorf("antigravity login: callback carried no authorization code")}:
			default:
			}
			return
		}
		writeAntigravityCallbackPage(w, http.StatusOK, true)
		select {
		case done <- antigravityCallbackResult{code: code}:
		default:
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(ln) }()
	defer server.Close()

	if err := opts.OpenBrowser(AntigravityAuthorizeURL(state, challenge, redirectURI)); err != nil {
		return nil, fmt.Errorf("antigravity login: open browser: %w", err)
	}

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("antigravity login: timed out waiting for the browser callback: %w", ctx.Err())
	case cb := <-done:
		if cb.err != nil {
			return nil, cb.err
		}
		info, err := exchangeAntigravityCode(ctx, opts, cb.code, verifier, redirectURI)
		if err != nil {
			return nil, err
		}
		result := &AntigravityLoginResult{Token: info}
		result.ProjectID, result.TierID, result.DiscoveryErr = fetchAntigravityProject(ctx, opts, info.AccessToken)
		return result, nil
	}
}

func writeAntigravityCallbackPage(w http.ResponseWriter, status int, ok bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if ok {
		fmt.Fprint(w, "<!doctype html><html><body style=\"font-family:sans-serif\"><h3>SeasAGI: Antigravity login received.</h3><p>You can close this tab and go back to the app.</p></body></html>")
		return
	}
	fmt.Fprint(w, "<!doctype html><html><body style=\"font-family:sans-serif\"><h3>SeasAGI: Antigravity login was not completed.</h3><p>You can close this tab and retry from the app.</p></body></html>")
}

// exchangeAntigravityCode swaps the authorization code for tokens.
// Form body WITH the client secret (Google requires it for this
// client). The response may omit refresh_token on re-consent; the
// caller then keeps the previously stored one.
func exchangeAntigravityCode(ctx context.Context, opts AntigravityLoginOptions, code, verifier, redirectURI string) (*OAuthTokenInfo, error) {
	tokenURL := opts.TokenURL
	if tokenURL == "" {
		tokenURL = AntigravityOAuthTokenURL
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {AntigravityOAuthClientID},
		"client_secret": {opts.ClientSecret},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("antigravity login: build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	resp, err := noRedirect.Do(req)
	if err != nil {
		return nil, fmt.Errorf("antigravity login: token endpoint request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("antigravity login: read token response: %w", err)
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
		return nil, fmt.Errorf("antigravity login: undecodable token response (HTTP %d)", resp.StatusCode)
	}
	if result.AccessToken == "" {
		return nil, fmt.Errorf("antigravity login: token response missing access_token")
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

// fetchAntigravityProject calls loadCodeAssist once with the
// Antigravity identity and returns the account's project and current
// tier. Discovery is a convenience, not a gate: any failure is
// reported in the error return and the caller proceeds without a
// project (it can be supplemented later; onboardUser provisioning is
// a follow-up, not part of the login).
func fetchAntigravityProject(ctx context.Context, opts AntigravityLoginOptions, accessToken string) (projectID, tierID string, err error) {
	base := opts.CodeAssistBaseURL
	if base == "" {
		base = AntigravityCodeAssistBaseURL
	}
	payload := map[string]any{
		"metadata": map[string]string{
			"ideType":    "ANTIGRAVITY",
			"platform":   "PLATFORM_UNSPECIFIED",
			"pluginType": "GEMINI",
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1internal:loadCodeAssist", bytes.NewReader(raw))
	if err != nil {
		return "", "", fmt.Errorf("antigravity login: build loadCodeAssist request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("User-Agent", AntigravityUserAgent())

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("antigravity login: loadCodeAssist request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", fmt.Errorf("antigravity login: read loadCodeAssist response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("antigravity login: loadCodeAssist returned %d", resp.StatusCode)
	}
	var parsed struct {
		CloudaicompanionProject string `json:"cloudaicompanionProject"`
		CurrentTier             struct {
			ID string `json:"id"`
		} `json:"currentTier"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", "", fmt.Errorf("antigravity login: undecodable loadCodeAssist response")
	}
	return parsed.CloudaicompanionProject, parsed.CurrentTier.ID, nil
}
