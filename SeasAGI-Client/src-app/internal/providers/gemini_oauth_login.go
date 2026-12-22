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
	"strings"
	"time"
)

// Gemini subscription OAuth login (PX-12 gap 1, third vendor): the
// localhost-callback authorization-code + PKCE flow the official Gemini
// CLI uses. Parameters verified 2026-12-20 against two independent
// open-source implementations (CLIProxyAPI, sub2api); see the design
// docs (pathway-params.md §3, journey doc §7.9).
//
// Three modes share this login (sub2api's taxonomy): google_one
// (personal account — no project needed, quota is account-bound),
// code_assist (enterprise subscription — a project_id is required by
// the backend, fetched automatically via loadCodeAssist after login,
// never hand-picked by the user in a console), and ai_studio (API-key
// based, does not use this flow at all).
//
// Two differences from Claude/Codex: the token endpoint requires the
// client secret even for this installed-app client (Google's rule for
// the bundled Gemini CLI client), so the caller supplies it — it is
// never hardcoded here; and whether Google rotates the refresh token
// could not be verified from public sources, so the result reports the
// refresh token the endpoint returned (empty when it did not rotate
// one in), and the caller keeps the previous token in that case.
const (
	GeminiOAuthAuthorizeURL = "https://accounts.google.com/o/oauth2/v2/auth"
	GeminiOAuthTokenURL     = "https://oauth2.googleapis.com/token"
	GeminiOAuthClientID     = "681255809395-oo8ft2oprdrnp9e3aqf6av3hmdib135j.apps.googleusercontent.com"
	GeminiOAuthRedirectURI  = "http://localhost:8085/oauth2callback"
	GeminiOAuthCallbackPort = 8085
	GeminiOAuthScopes       = "https://www.googleapis.com/auth/cloud-platform https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/userinfo.profile"
	// Code Assist backend used for the post-login project discovery.
	GeminiCodeAssistBaseURL = "https://cloudcode-pa.googleapis.com"
)

// Login modes for the three Google forms (the third form, ai_studio,
// is an API-key channel and never reaches this flow). The UI offers
// all three when the user picks Google.
const (
	// GeminiModeGoogleOne: personal Google account subscription.
	// No project is needed; quota is account-bound.
	GeminiModeGoogleOne = "google_one"
	// GeminiModeCodeAssist: enterprise Code Assist subscription. The
	// backend requires a project_id, discovered automatically after
	// login (best-effort, never hand-picked by the user).
	GeminiModeCodeAssist = "code_assist"
)

// GeminiLoginOptions carries the injectable seams of the login flow.
type GeminiLoginOptions struct {
	// OpenBrowser opens the authorize URL in the user's browser (required).
	OpenBrowser func(url string) error
	// Mode selects the Google form: GeminiModeGoogleOne or
	// GeminiModeCodeAssist. Empty means google_one (no discovery).
	Mode string
	// ClientSecret is the installed-app client secret for the bundled
	// Gemini CLI client (required by Google's token endpoint). Supplied
	// by the caller (channel config / environment), never hardcoded.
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

// GeminiLoginResult extends the token pair with the Code Assist
// discovery outcome. ProjectID/TierID are empty for google_one accounts
// and whenever discovery failed (DiscoveryErr then says why) — neither
// blocks the login.
type GeminiLoginResult struct {
	Token        *OAuthTokenInfo
	ProjectID    string
	TierID       string
	DiscoveryErr error
}

// GeminiAuthorizeURL builds the browser authorize URL for one login attempt.
func GeminiAuthorizeURL(state, challenge, redirectURI string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", GeminiOAuthClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", GeminiOAuthScopes)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	return GeminiOAuthAuthorizeURL + "?" + q.Encode()
}

type geminiCallbackResult struct {
	code string
	err  error
}

// RunGeminiSubscriptionLogin runs the full flow: localhost callback
// listener, browser authorize (state-verified), form exchange with the
// client secret, then a best-effort Code Assist project discovery. The
// caller persists the refresh token through the channel's
// keychain-backed save path; errors never carry token plaintext or the
// client secret.
func RunGeminiSubscriptionLogin(ctx context.Context, opts GeminiLoginOptions) (*GeminiLoginResult, error) {
	if opts.OpenBrowser == nil {
		return nil, fmt.Errorf("gemini login: no browser opener configured")
	}
	if strings.TrimSpace(opts.ClientSecret) == "" {
		return nil, fmt.Errorf("gemini login: client secret is not configured")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	verifier, challenge, err := GeneratePKCE()
	if err != nil {
		return nil, fmt.Errorf("gemini login: generate PKCE: %w", err)
	}
	state, err := GenerateOAuthState()
	if err != nil {
		return nil, fmt.Errorf("gemini login: generate state: %w", err)
	}

	listenAddr := opts.ListenAddr
	if listenAddr == "" {
		listenAddr = fmt.Sprintf("127.0.0.1:%d", GeminiOAuthCallbackPort)
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, fmt.Errorf("gemini login: cannot listen for the OAuth callback on %s (port %d may be in use, e.g. by the Gemini CLI itself — close it and retry): %w", listenAddr, GeminiOAuthCallbackPort, err)
	}
	defer ln.Close()
	redirectURI := GeminiOAuthRedirectURI
	if opts.ListenAddr != "" {
		if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
			redirectURI = fmt.Sprintf("http://localhost:%d/oauth2callback", tcpAddr.Port)
		}
	}

	done := make(chan geminiCallbackResult, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth2callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		// State first: a mismatched callback is not ours, never exchange.
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			// Not our callback (stale tab, browser prefetch, another
			// local process): refuse it, but keep waiting for the real
			// one instead of aborting the whole login.
			writeGeminiCallbackPage(w, http.StatusBadRequest, false)
			return
		}
		if oauthErr := q.Get("error"); oauthErr != "" {
			writeGeminiCallbackPage(w, http.StatusBadRequest, false)
			msg := "gemini login: authorization was not completed"
			if isSafeOAuthErrorCode(oauthErr) {
				msg += " (" + oauthErr + ")"
			}
			select {
			case done <- geminiCallbackResult{err: fmt.Errorf("%s", msg)}:
			default:
			}
			return
		}
		code := q.Get("code")
		if code == "" {
			writeGeminiCallbackPage(w, http.StatusBadRequest, false)
			select {
			case done <- geminiCallbackResult{err: fmt.Errorf("gemini login: callback carried no authorization code")}:
			default:
			}
			return
		}
		writeGeminiCallbackPage(w, http.StatusOK, true)
		select {
		case done <- geminiCallbackResult{code: code}:
		default:
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(ln) }()
	defer server.Close()

	if err := opts.OpenBrowser(GeminiAuthorizeURL(state, challenge, redirectURI)); err != nil {
		return nil, fmt.Errorf("gemini login: open browser: %w", err)
	}

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("gemini login: timed out waiting for the browser callback: %w", ctx.Err())
	case cb := <-done:
		if cb.err != nil {
			return nil, cb.err
		}
		info, err := exchangeGeminiCode(ctx, opts, cb.code, verifier, redirectURI)
		if err != nil {
			return nil, err
		}
		result := &GeminiLoginResult{Token: info}
		// Project discovery is a code_assist-only step: google_one
		// accounts need no project at all. Even for code_assist it is
		// best-effort — a discovery failure must not fail an otherwise
		// good login; the project can be supplemented later.
		if opts.Mode == GeminiModeCodeAssist {
			result.ProjectID, result.TierID, result.DiscoveryErr = fetchCodeAssistProject(ctx, opts, info.AccessToken)
		}
		return result, nil
	}
}

func writeGeminiCallbackPage(w http.ResponseWriter, status int, ok bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if ok {
		fmt.Fprint(w, "<!doctype html><html><body style=\"font-family:sans-serif\"><h3>SeasAGI: Gemini login received.</h3><p>You can close this tab and go back to the app.</p></body></html>")
		return
	}
	fmt.Fprint(w, "<!doctype html><html><body style=\"font-family:sans-serif\"><h3>SeasAGI: Gemini login was not completed.</h3><p>You can close this tab and retry from the app.</p></body></html>")
}

// exchangeGeminiCode swaps the authorization code for tokens. Form body
// WITH the client secret (Google requires it for this client). The
// response may omit refresh_token on re-consent; the caller then keeps
// the previously stored one.
func exchangeGeminiCode(ctx context.Context, opts GeminiLoginOptions, code, verifier, redirectURI string) (*OAuthTokenInfo, error) {
	tokenURL := opts.TokenURL
	if tokenURL == "" {
		tokenURL = GeminiOAuthTokenURL
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {GeminiOAuthClientID},
		"client_secret": {opts.ClientSecret},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("gemini login: build token request: %w", err)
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
		return nil, fmt.Errorf("gemini login: token endpoint request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("gemini login: read token response: %w", err)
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
		return nil, fmt.Errorf("gemini login: undecodable token response (HTTP %d)", resp.StatusCode)
	}
	if result.AccessToken == "" {
		return nil, fmt.Errorf("gemini login: token response missing access_token")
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

// fetchCodeAssistProject calls loadCodeAssist once and returns the
// account's Code Assist project and current tier. It is a discovery
// convenience, not a gate: any failure is reported in the error return
// and the caller proceeds without a project.
func fetchCodeAssistProject(ctx context.Context, opts GeminiLoginOptions, accessToken string) (projectID, tierID string, err error) {
	base := opts.CodeAssistBaseURL
	if base == "" {
		base = GeminiCodeAssistBaseURL
	}
	payload := map[string]any{
		"metadata": map[string]string{
			"ideType":    "IDE_UNSPECIFIED",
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
		return "", "", fmt.Errorf("gemini login: build loadCodeAssist request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("gemini login: loadCodeAssist request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", fmt.Errorf("gemini login: read loadCodeAssist response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("gemini login: loadCodeAssist returned %d", resp.StatusCode)
	}
	var parsed struct {
		CloudaicompanionProject string `json:"cloudaicompanionProject"`
		CurrentTier             struct {
			ID string `json:"id"`
		} `json:"currentTier"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", "", fmt.Errorf("gemini login: undecodable loadCodeAssist response")
	}
	return parsed.CloudaicompanionProject, parsed.CurrentTier.ID, nil
}
