package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
	"github.com/SeasAGI/SeasAGI-Server/shared/i18n"
)

// oauthProviderConfig describes an OAuth provider's endpoints and credentials (credentials are stored server-side only).
type oauthProviderConfig struct {
	Name         string
	ClientID     string
	ClientSecret string
	AuthorizeURL string // Third-party authorize page (browser 302 redirect target)
	TokenURL     string
	UserInfoURL  string
	EmailsURL    string // Only needed by GitHub (fallback for the user's primary email)
}

// OAuthProviderInfo is the provider summary sent to the client (without secrets).
type OAuthProviderInfo struct {
	Name     string `json:"name"`
	ClientID string `json:"client_id"`
}

type oauthUserInfo struct {
	ProviderUserID string
	Email          string
	// EmailVerified is the provider's own verification flag for the
	// returned email (OIDC email_verified / GitHub verified entry). The
	// email-binding path refuses unverified emails (ON-1, 2026-12-18):
	// binding by an unverified address is an account-takeover vector.
	EmailVerified bool
}

const oauthHTTPTimeout = 15 * time.Second

// oauthCallbackPath / oauthStartPath are the externally exposed OAuth callback and redirect page paths.
const (
	oauthCallbackPath = "/api/v1/auth/oauth/callback"
	oauthStartPath    = "/api/v1/auth/oauth/start"
)

// GetOAuthProviders returns the third-party login methods configured on the server (for the client to render buttons dynamically).
func GetOAuthProviders(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"providers": listConfiguredProviders()})
}

// oauthSession is one third-party login session: the client first creates a session, and after the browser completes authorization the client polls for the result.
type oauthSession struct {
	SessionID    string
	Provider     string
	State        string
	CodeVerifier string // Google performs PKCE server-side; GitHub OAuth App does not support it
	Status       string // pending | completed | failed
	AccessToken  string
	RefreshToken string
	Error        string
	CreatedAt    time.Time
}

const oauthSessionTTL = 10 * time.Minute

var (
	oauthSessionsMu sync.Mutex
	oauthSessions   = map[string]*oauthSession{}
)

// These indirections keep production behaviour unchanged while letting tests replace
// the random source and the outbound OAuth calls without hitting real providers.
var (
	randRead                     = rand.Read
	exchangeAuthorizationCodeFn  = exchangeAuthorizationCode
	fetchUserInfoFn              = fetchUserInfo
	findOrCreateUserByIdentityFn = findOrCreateUserByIdentity
)

func saveOAuthSession(s *oauthSession) {
	oauthSessionsMu.Lock()
	defer oauthSessionsMu.Unlock()
	oauthSessions[s.SessionID] = s
}

func getOAuthSession(id string) (*oauthSession, bool) {
	oauthSessionsMu.Lock()
	defer oauthSessionsMu.Unlock()
	s, ok := oauthSessions[id]
	return s, ok
}

func findOAuthSessionByState(state string) *oauthSession {
	oauthSessionsMu.Lock()
	defer oauthSessionsMu.Unlock()
	for _, s := range oauthSessions {
		if s.State == state {
			return s
		}
	}
	return nil
}

func completeOAuthSession(id, accessToken, refreshToken string) {
	oauthSessionsMu.Lock()
	defer oauthSessionsMu.Unlock()
	if s, ok := oauthSessions[id]; ok {
		s.Status = "completed"
		s.AccessToken = accessToken
		s.RefreshToken = refreshToken
	}
}

func failOAuthSession(id, msg string) {
	oauthSessionsMu.Lock()
	defer oauthSessionsMu.Unlock()
	if s, ok := oauthSessions[id]; ok {
		s.Status = "failed"
		s.Error = msg
	}
}

func cleanupExpiredOAuthSessions() {
	oauthSessionsMu.Lock()
	defer oauthSessionsMu.Unlock()
	now := time.Now()
	for id, s := range oauthSessions {
		if now.Sub(s.CreatedAt) > oauthSessionTTL {
			delete(oauthSessions, id)
		}
	}
}

// AuthorizeOAuth creates a third-party login session and returns the authorize redirect URL the browser should open.
// Client flow: POST /auth/oauth/authorize -> open authorize_url -> after authorization, poll /auth/oauth/poll.
func AuthorizeOAuth(c *gin.Context) {
	var req struct {
		Provider string `json:"provider" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	providerName := strings.ToLower(strings.TrimSpace(req.Provider))
	cfg, ok := resolveProvider(providerName)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": i18n.TFromContext(c, "auth.oauthUnsupportedProvider")})
		return
	}
	if cfg.ClientID == "" || cfg.ClientSecret == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": i18n.TFromContext(c, "auth.oauthUnavailable")})
		return
	}

	sessionID, err := randomHex(16)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": i18n.TFromContext(c, "auth.tokenGenerationFailed")})
		return
	}
	state, err := randomHex(16)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": i18n.TFromContext(c, "auth.tokenGenerationFailed")})
		return
	}
	// Google and HuggingFace use server-side PKCE (S256) to protect the authorization code; GitHub OAuth App does not support PKCE.
	codeVerifier := ""
	if cfg.Name == "google" || cfg.Name == "huggingface" {
		if codeVerifier, err = randomHex(32); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": i18n.TFromContext(c, "auth.tokenGenerationFailed")})
			return
		}
	}

	cleanupExpiredOAuthSessions()
	saveOAuthSession(&oauthSession{
		SessionID:    sessionID,
		Provider:     cfg.Name,
		State:        state,
		CodeVerifier: codeVerifier,
		Status:       "pending",
		CreatedAt:    time.Now(),
	})

	authorizeURL := publicBaseURL() + oauthStartPath + "?session_id=" + url.QueryEscape(sessionID)
	c.JSON(http.StatusOK, gin.H{"session_id": sessionID, "authorize_url": authorizeURL})
}

// StartOAuth is the authorize redirect page opened by the browser: after validating the session it 302s to the third-party authorize page.
func StartOAuth(c *gin.Context) {
	sessionID := c.Query("session_id")
	sess, ok := getOAuthSession(sessionID)
	if !ok || time.Since(sess.CreatedAt) > oauthSessionTTL {
		c.Data(http.StatusBadRequest, "text/html; charset=utf-8",
			[]byte(oauthPageHTML(i18n.TFromContext(c, "auth.oauthPageInvalidSession"))))
		return
	}
	cfg, ok := resolveProvider(sess.Provider)
	if !ok || cfg.ClientID == "" {
		c.Data(http.StatusBadRequest, "text/html; charset=utf-8",
			[]byte(oauthPageHTML(i18n.TFromContext(c, "auth.oauthUnavailable"))))
		return
	}

	redirectURI := publicBaseURL() + oauthCallbackPath
	params := url.Values{
		"client_id":     {cfg.ClientID},
		"redirect_uri":  {redirectURI},
		"response_type": {"code"},
		"state":         {sess.State},
	}
	switch cfg.Name {
	case "google":
		params.Set("scope", "openid email profile")
		params.Set("code_challenge", oauthS256CodeChallenge(sess.CodeVerifier))
		params.Set("code_challenge_method", "S256")
	case "github":
		params.Set("scope", "read:user user:email")
	case "huggingface":
		params.Set("scope", "openid profile email")
		params.Set("code_challenge", oauthS256CodeChallenge(sess.CodeVerifier))
		params.Set("code_challenge_method", "S256")
	}
	c.Redirect(http.StatusFound, cfg.AuthorizeURL+"?"+params.Encode())
}

// OAuthCallback is the callback after third-party authorization completes: the server exchanges for user info, persists it, and issues the platform JWT.
func OAuthCallback(c *gin.Context) {
	sess := findOAuthSessionByState(c.Query("state"))
	if sess == nil {
		c.Data(http.StatusBadRequest, "text/html; charset=utf-8",
			[]byte(oauthPageHTML(i18n.TFromContext(c, "auth.oauthPageInvalidSession"))))
		return
	}

	fail := func(msg string) {
		failOAuthSession(sess.SessionID, msg)
		page := i18n.TFromContext(c, "auth.oauthPageFailed")
		c.Data(http.StatusOK, "text/html; charset=utf-8",
			[]byte(oauthPageHTML(strings.ReplaceAll(page, "%s", msg))))
	}

	if errParam := c.Query("error"); errParam != "" {
		fail(i18n.TFromContext(c, "auth.oauthDenied"))
		return
	}

	code := c.Query("code")
	if code == "" {
		fail(i18n.TFromContext(c, "auth.oauthExchangeFailed"))
		return
	}

	cfg, ok := resolveProvider(sess.Provider)
	if !ok || cfg.ClientID == "" || cfg.ClientSecret == "" {
		fail(i18n.TFromContext(c, "auth.oauthUnavailable"))
		return
	}

	providerToken, err := exchangeAuthorizationCodeFn(cfg, code, publicBaseURL()+oauthCallbackPath, sess.CodeVerifier)
	if err != nil {
		fail(i18n.TFromContext(c, "auth.oauthExchangeFailed"))
		return
	}

	info, err := fetchUserInfoFn(cfg, providerToken)
	if err != nil {
		fail(i18n.TFromContext(c, "auth.oauthUserInfoFailed"))
		return
	}

	userID, err := findOrCreateUserByIdentityFn(cfg.Name, info.ProviderUserID, info.Email, info.EmailVerified)
	if err != nil {
		fail(i18n.TFromContext(c, "auth.tokenGenerationFailed"))
		return
	}

	accessToken, err := generateAccessToken(userID, info.Email)
	if err != nil {
		fail(i18n.TFromContext(c, "auth.tokenGenerationFailed"))
		return
	}
	refreshToken, err := generateRefreshToken(userID)
	if err != nil {
		fail(i18n.TFromContext(c, "auth.tokenGenerationFailed"))
		return
	}

	completeOAuthSession(sess.SessionID, accessToken, refreshToken)
	c.Data(http.StatusOK, "text/html; charset=utf-8",
		[]byte(oauthPageHTML(i18n.TFromContext(c, "auth.oauthPageSuccess"))))
}

// PollOAuth lets the client poll the login result: pending / completed (with platform JWT) / failed (with reason).
func PollOAuth(c *gin.Context) {
	var req struct {
		SessionID string `json:"session_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	cleanupExpiredOAuthSessions()

	sess, ok := getOAuthSession(req.SessionID)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": i18n.TFromContext(c, "auth.oauthSessionNotFound")})
		return
	}
	switch sess.Status {
	case "completed":
		c.JSON(http.StatusOK, gin.H{
			"status":        "completed",
			"access_token":  sess.AccessToken,
			"refresh_token": sess.RefreshToken,
			"expires_in":    86400,
		})
	case "failed":
		c.JSON(http.StatusOK, gin.H{"status": "failed", "error": sess.Error})
	default:
		c.JSON(http.StatusOK, gin.H{"status": "pending"})
	}
}

// resolveProvider returns the provider config and credentials (from environment variables) by name.
func resolveProvider(name string) (*oauthProviderConfig, bool) {
	switch strings.ToLower(name) {
	case "google":
		return &oauthProviderConfig{
			Name:         "google",
			ClientID:     os.Getenv("GOOGLE_CLIENT_ID"),
			ClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET"),
			AuthorizeURL: "https://accounts.google.com/o/oauth2/v2/auth",
			TokenURL:     "https://oauth2.googleapis.com/token",
			UserInfoURL:  "https://www.googleapis.com/oauth2/v3/userinfo",
		}, true
	case "github":
		return &oauthProviderConfig{
			Name:         "github",
			ClientID:     os.Getenv("GITHUB_CLIENT_ID"),
			ClientSecret: os.Getenv("GITHUB_CLIENT_SECRET"),
			AuthorizeURL: "https://github.com/login/oauth/authorize",
			TokenURL:     "https://github.com/login/oauth/access_token",
			UserInfoURL:  "https://api.github.com/user",
			EmailsURL:    "https://api.github.com/user/emails",
		}, true
	case "huggingface":
		return &oauthProviderConfig{
			Name:         "huggingface",
			ClientID:     os.Getenv("HUGGINGFACE_CLIENT_ID"),
			ClientSecret: os.Getenv("HUGGINGFACE_CLIENT_SECRET"),
			AuthorizeURL: "https://huggingface.co/oauth/authorize",
			TokenURL:     "https://huggingface.co/oauth/token",
			UserInfoURL:  "https://huggingface.co/oauth/userinfo",
		}, true
	}
	return nil, false
}

// listConfiguredProviders returns providers with both client_id and client_secret configured.
func listConfiguredProviders() []OAuthProviderInfo {
	providers := []OAuthProviderInfo{}
	for _, name := range []string{"google", "github", "huggingface"} {
		if cfg, ok := resolveProvider(name); ok && cfg.ClientID != "" && cfg.ClientSecret != "" {
			providers = append(providers, OAuthProviderInfo{Name: cfg.Name, ClientID: cfg.ClientID})
		}
	}
	return providers
}

// publicBaseURL returns the externally reachable base URL of the server (used to build the callback and authorize redirect page).
func publicBaseURL() string {
	base := strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL"))
	if base == "" {
		base = strings.TrimSpace(os.Getenv("API_BASE_URL"))
	}
	if base == "" {
		base = "http://localhost:9318"
	}
	return strings.TrimRight(base, "/")
}

// oauthS256CodeChallenge computes the PKCE S256 code_challenge.
func oauthS256CodeChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// exchangeAuthorizationCode exchanges the authorization code for an access_token from the provider.
func exchangeAuthorizationCode(cfg *oauthProviderConfig, code, redirectURI, codeVerifier string) (string, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {cfg.ClientID},
		"client_secret": {cfg.ClientSecret},
	}
	if codeVerifier != "" {
		form.Set("code_verifier", codeVerifier)
	}

	httpReq, err := http.NewRequest(http.MethodPost, cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Accept", "application/json")

	httpClient := &http.Client{Timeout: oauthHTTPTimeout}
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint returned %d", resp.StatusCode)
	}

	var tokenResp struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return "", err
	}
	if tokenResp.AccessToken == "" {
		return "", fmt.Errorf("empty access token")
	}
	return tokenResp.AccessToken, nil
}

// fetchUserInfo fetches provider user info and returns a stable provider_user_id and email.
func fetchUserInfo(cfg *oauthProviderConfig, accessToken string) (*oauthUserInfo, error) {
	body, err := oauthGetJSON(cfg.UserInfoURL, accessToken)
	if err != nil {
		return nil, err
	}

	info := &oauthUserInfo{}
	switch cfg.Name {
	case "google", "huggingface":
		var payload struct {
			Sub           string `json:"sub"`
			Email         string `json:"email"`
			EmailVerified bool   `json:"email_verified"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, err
		}
		if payload.Sub == "" {
			return nil, fmt.Errorf("missing sub")
		}
		info.ProviderUserID = payload.Sub
		info.Email = payload.Email
		info.EmailVerified = payload.EmailVerified
	case "github":
		var payload struct {
			ID    int64  `json:"id"`
			Email string `json:"email"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, err
		}
		if payload.ID == 0 {
			return nil, fmt.Errorf("missing id")
		}
		info.ProviderUserID = strconv.FormatInt(payload.ID, 10)
		info.Email = payload.Email
		if info.Email == "" {
			email, err := fetchGitHubPrimaryEmail(cfg, accessToken)
			if err != nil {
				return nil, err
			}
			info.Email = email
			// fetchGitHubPrimaryEmail only returns a primary + verified entry.
			info.EmailVerified = true
		} else {
			info.EmailVerified = githubEmailIsVerified(cfg, accessToken, info.Email)
		}
	default:
		return nil, fmt.Errorf("unsupported provider")
	}

	if info.Email == "" {
		return nil, fmt.Errorf("email is required")
	}
	return info, nil
}

// fetchGitHubPrimaryEmail falls back to fetching the primary email from /user/emails.
func fetchGitHubPrimaryEmail(cfg *oauthProviderConfig, accessToken string) (string, error) {
	body, err := oauthGetJSON(cfg.EmailsURL, accessToken)
	if err != nil {
		return "", err
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := json.Unmarshal(body, &emails); err != nil {
		return "", err
	}
	for _, e := range emails {
		if e.Primary && e.Verified {
			return e.Email, nil
		}
	}
	return "", fmt.Errorf("no verified email")
}

func oauthGetJSON(endpoint, accessToken string) ([]byte, error) {
	httpReq, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+accessToken)
	httpReq.Header.Set("Accept", "application/json")

	httpClient := &http.Client{Timeout: oauthHTTPTimeout}
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("userinfo endpoint returned %d", resp.StatusCode)
	}
	return body, nil
}

// githubEmailIsVerified reports whether /user/emails lists the address as
// verified for this GitHub account. Fetch/parse failure counts as
// unverified (fail closed for the binding decision).
func githubEmailIsVerified(cfg *oauthProviderConfig, accessToken, email string) bool {
	body, err := oauthGetJSON(cfg.EmailsURL, accessToken)
	if err != nil {
		return false
	}
	var emails []struct {
		Email    string `json:"email"`
		Verified bool   `json:"verified"`
	}
	if err := json.Unmarshal(body, &emails); err != nil {
		return false
	}
	for _, e := range emails {
		if e.Verified && strings.EqualFold(e.Email, email) {
			return true
		}
	}
	return false
}

// findOrCreateUserByIdentity resolves the platform account in order: reuse by identity -> bind by email -> create new user.
// Email-based binding and new-account creation require a provider-verified
// email (ON-1, 2026-12-18); identity reuse does not consult the email.
func findOrCreateUserByIdentity(provider, providerUserID, email string, emailVerified bool) (string, error) {
	if database.DB == nil {
		return "", fmt.Errorf("database not initialized")
	}
	if providerUserID == "" || email == "" {
		return "", fmt.Errorf("provider user id and email are required")
	}
	email = strings.ToLower(email)

	var userID string
	err := database.DB.QueryRow(
		`SELECT user_id FROM oauth_identities WHERE provider = ? AND provider_user_id = ?`,
		provider, providerUserID,
	).Scan(&userID)
	if err == nil {
		return userID, nil
	}

	if !emailVerified {
		return "", fmt.Errorf("provider email is not verified; refusing to bind or create an account by email")
	}

	// If a platform account with the same email already exists, bind the identity instead of creating a new one.
	err = database.DB.QueryRow(`SELECT user_id FROM users WHERE email = ?`, email).Scan(&userID)
	if err == nil {
		if _, err := database.DB.Exec(
			`INSERT INTO oauth_identities (user_id, provider, provider_user_id, email) VALUES (?, ?, ?, ?)`,
			userID, provider, providerUserID, email,
		); err != nil {
			return "", fmt.Errorf("bind identity failed: %w", err)
		}
		return userID, nil
	}

	// New user: random placeholder password (cannot log in with a password, only via OAuth).
	newUserID := fmt.Sprintf("user_%d", time.Now().UnixNano())
	placeholder, err := randomHex(32)
	if err != nil {
		return "", err
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(placeholder), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	if _, err := database.DB.Exec(
		`INSERT INTO users (user_id, email, hashed_password) VALUES (?, ?, ?)`,
		newUserID, email, string(hashed),
	); err != nil {
		return "", fmt.Errorf("create user failed: %w", err)
	}
	if _, err := database.DB.Exec(
		`INSERT INTO oauth_identities (user_id, provider, provider_user_id, email) VALUES (?, ?, ?, ?)`,
		newUserID, provider, providerUserID, email,
	); err != nil {
		return "", fmt.Errorf("create identity failed: %w", err)
	}
	return newUserID, nil
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := randRead(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// oauthPageHTML generates the authorization result page (feedback to the user before the browser closes).
func oauthPageHTML(message string) string {
	return `<!doctype html><html><head><meta charset="utf-8">` +
		`<title>SeasAGI</title>` +
		`<meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<style>body{font-family:-apple-system,'Segoe UI',Roboto,'PingFang SC','Microsoft YaHei',sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;background:#0f1115;color:#e8eaed}` +
		`.card{text-align:center;padding:40px 48px;border-radius:12px;background:#1b1f27;box-shadow:0 8px 30px rgba(0,0,0,.35)}` +
		`h1{font-size:20px;margin:0 0 12px}p{margin:0;color:#9aa0a6;font-size:14px;max-width:420px;line-height:1.6}</style></head>` +
		`<body><div class="card"><h1>SeasAGI</h1><p>` + html.EscapeString(message) + `</p></div></body></html>`
}
