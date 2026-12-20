package auth

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

// TestMain pins the locales directory to an empty directory: in the test environment i18n.T deterministically falls back to the key name,
// so assertions do not depend on SEASAGI_LOCALES_DIR or the working directory of the developer's machine.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "seasagi-locales-empty")
	if err == nil {
		_ = os.Setenv("SEASAGI_LOCALES_DIR", dir)
		code := m.Run()
		_ = os.RemoveAll(dir)
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// performOAuthRequest builds a gin test request, calls the handler, and returns the response recorder.
func performOAuthRequest(handler gin.HandlerFunc, method, target string, body io.Reader) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, body)
	if body != nil {
		c.Request.Header.Set("Content-Type", "application/json")
	}
	handler(c)
	return w
}

// authorizeViaHandler creates a session through AuthorizeOAuth and returns the session_id.
func authorizeViaHandler(t *testing.T, provider string) (sessionID, authorizeURL string) {
	t.Helper()
	w := performOAuthRequest(AuthorizeOAuth, http.MethodPost, "/api/v1/auth/oauth/authorize",
		strings.NewReader(`{"provider":"`+provider+`"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("authorize failed: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		SessionID    string `json:"session_id"`
		AuthorizeURL string `json:"authorize_url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal authorize response failed: %v", err)
	}
	if resp.SessionID == "" || resp.AuthorizeURL == "" {
		t.Fatalf("unexpected authorize response: %s", w.Body.String())
	}
	return resp.SessionID, resp.AuthorizeURL
}

func TestOAuthProviderInfoJSON(t *testing.T) {
	info := OAuthProviderInfo{Name: "google", ClientID: "cid-123"}
	data, err := json.Marshal(info)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var got OAuthProviderInfo
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if got.Name != "google" || got.ClientID != "cid-123" {
		t.Fatalf("unexpected round-trip result: %+v", got)
	}
	if string(data) != `{"name":"google","client_id":"cid-123"}` {
		t.Fatalf("unexpected JSON: %s", data)
	}
}

func TestListConfiguredProviders(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "g-id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "g-secret")
	t.Setenv("GITHUB_CLIENT_ID", "h-id")
	t.Setenv("GITHUB_CLIENT_SECRET", "h-secret")

	providers := listConfiguredProviders()
	if len(providers) != 2 {
		t.Fatalf("expected 2 providers, got %d: %+v", len(providers), providers)
	}
	if providers[0].Name != "google" || providers[0].ClientID != "g-id" {
		t.Fatalf("unexpected google provider: %+v", providers[0])
	}
	if providers[1].Name != "github" || providers[1].ClientID != "h-id" {
		t.Fatalf("unexpected github provider: %+v", providers[1])
	}

	// A provider missing a secret should not be offered.
	t.Setenv("GITHUB_CLIENT_SECRET", "")
	providers = listConfiguredProviders()
	if len(providers) != 1 || providers[0].Name != "google" {
		t.Fatalf("expected only google, got %+v", providers)
	}
}

func TestAuthorizeOAuthCreatesSession(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "g-id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "g-secret")
	t.Setenv("PUBLIC_BASE_URL", "http://127.0.0.1:9318")

	sessionID, authorizeURL := authorizeViaHandler(t, "google")
	if !strings.HasPrefix(authorizeURL, "http://127.0.0.1:9318/api/v1/auth/oauth/start?session_id=") {
		t.Fatalf("unexpected authorize_url: %q", authorizeURL)
	}

	sess, ok := getOAuthSession(sessionID)
	if !ok {
		t.Fatal("session not saved")
	}
	if sess.Provider != "google" || sess.Status != "pending" {
		t.Fatalf("unexpected session: %+v", sess)
	}
	if sess.State == "" || sess.CodeVerifier == "" {
		t.Fatalf("expected state and google PKCE verifier: %+v", sess)
	}
}

func TestAuthorizeOAuthGitHubHasNoVerifier(t *testing.T) {
	t.Setenv("GITHUB_CLIENT_ID", "h-id")
	t.Setenv("GITHUB_CLIENT_SECRET", "h-secret")

	sessionID, _ := authorizeViaHandler(t, "github")
	sess, ok := getOAuthSession(sessionID)
	if !ok {
		t.Fatal("session not saved")
	}
	if sess.Provider != "github" || sess.CodeVerifier != "" {
		t.Fatalf("github OAuth App should not use PKCE: %+v", sess)
	}
}

func TestAuthorizeOAuthUnsupportedProvider(t *testing.T) {
	w := performOAuthRequest(AuthorizeOAuth, http.MethodPost, "/api/v1/auth/oauth/authorize",
		strings.NewReader(`{"provider":"microsoft"}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	// The test environment has empty locales, so i18n falls back to returning the key name.
	if !strings.Contains(w.Body.String(), "auth.oauthUnsupportedProvider") {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestAuthorizeOAuthProviderNotConfigured(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "")
	t.Setenv("GOOGLE_CLIENT_SECRET", "")

	w := performOAuthRequest(AuthorizeOAuth, http.MethodPost, "/api/v1/auth/oauth/authorize",
		strings.NewReader(`{"provider":"google"}`))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "auth.oauthUnavailable") {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestStartOAuthRedirectsToProvider(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "g-id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "g-secret")
	t.Setenv("PUBLIC_BASE_URL", "http://127.0.0.1:9318")

	sessionID, _ := authorizeViaHandler(t, "google")
	sess, _ := getOAuthSession(sessionID)

	w := performOAuthRequest(StartOAuth, http.MethodGet, "/api/v1/auth/oauth/start?session_id="+sessionID, nil)
	if w.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d: %s", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	if !strings.HasPrefix(loc, "https://accounts.google.com/o/oauth2/v2/auth?") {
		t.Fatalf("unexpected redirect location: %q", loc)
	}
	for _, want := range []string{
		"client_id=g-id",
		"response_type=code",
		"scope=openid+email+profile",
		"code_challenge_method=S256",
		"code_challenge=" + oauthS256CodeChallenge(sess.CodeVerifier),
		"state=" + sess.State,
		"redirect_uri=" + url.QueryEscape("http://127.0.0.1:9318/api/v1/auth/oauth/callback"),
	} {
		if !strings.Contains(loc, want) {
			t.Fatalf("redirect missing %q: %q", want, loc)
		}
	}
}

func TestStartOAuthInvalidSession(t *testing.T) {
	w := performOAuthRequest(StartOAuth, http.MethodGet, "/api/v1/auth/oauth/start?session_id=nope", nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "auth.oauthPageInvalidSession") {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestOAuthCallbackInvalidState(t *testing.T) {
	w := performOAuthRequest(OAuthCallback, http.MethodGet, "/api/v1/auth/oauth/callback?code=x&state=bogus", nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "auth.oauthPageInvalidSession") {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestOAuthCallbackUserDenied(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "g-id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "g-secret")

	sessionID, _ := authorizeViaHandler(t, "google")
	sess, _ := getOAuthSession(sessionID)

	w := performOAuthRequest(OAuthCallback, http.MethodGet,
		"/api/v1/auth/oauth/callback?error=access_denied&state="+sess.State, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 html, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "auth.oauthPageFailed") {
		t.Fatalf("expected failure page, got: %s", w.Body.String())
	}

	// The session is marked failed, so client polling should get failed with a reason.
	w = performOAuthRequest(PollOAuth, http.MethodPost, "/api/v1/auth/oauth/poll",
		strings.NewReader(`{"session_id":"`+sessionID+`"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("poll failed: %d %s", w.Code, w.Body.String())
	}
	var poll struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &poll); err != nil {
		t.Fatalf("unmarshal poll response failed: %v", err)
	}
	if poll.Status != "failed" || poll.Error != "auth.oauthDenied" {
		t.Fatalf("unexpected poll result: %+v", poll)
	}
}

func TestPollOAuthPending(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "g-id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "g-secret")

	sessionID, _ := authorizeViaHandler(t, "google")
	w := performOAuthRequest(PollOAuth, http.MethodPost, "/api/v1/auth/oauth/poll",
		strings.NewReader(`{"session_id":"`+sessionID+`"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("poll failed: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"status":"pending"`) {
		t.Fatalf("expected pending, got: %s", w.Body.String())
	}
}

func TestPollOAuthCompleted(t *testing.T) {
	saveOAuthSession(&oauthSession{
		SessionID: "sess-complete", Provider: "google", State: "st-complete",
		Status: "pending", CreatedAt: time.Now(),
	})
	completeOAuthSession("sess-complete", "access-1", "refresh-1")

	w := performOAuthRequest(PollOAuth, http.MethodPost, "/api/v1/auth/oauth/poll",
		strings.NewReader(`{"session_id":"sess-complete"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("poll failed: %d %s", w.Code, w.Body.String())
	}
	var poll struct {
		Status       string `json:"status"`
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &poll); err != nil {
		t.Fatalf("unmarshal poll response failed: %v", err)
	}
	if poll.Status != "completed" || poll.AccessToken != "access-1" || poll.RefreshToken != "refresh-1" || poll.ExpiresIn != 86400 {
		t.Fatalf("unexpected poll result: %+v", poll)
	}
}

func TestPollOAuthUnknownSession(t *testing.T) {
	w := performOAuthRequest(PollOAuth, http.MethodPost, "/api/v1/auth/oauth/poll",
		strings.NewReader(`{"session_id":"missing"}`))
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "auth.oauthSessionNotFound") {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

// TestPublicBaseURLFallback verifies the community edition publicBaseURL's three-level fallback:
// PUBLIC_BASE_URL -> API_BASE_URL -> default local address.
func TestPublicBaseURLFallback(t *testing.T) {
	t.Setenv("PUBLIC_BASE_URL", "http://public.example.com")
	t.Setenv("API_BASE_URL", "http://api.example.com")
	if got := publicBaseURL(); got != "http://public.example.com" {
		t.Fatalf("expected PUBLIC_BASE_URL, got %q", got)
	}

	t.Setenv("PUBLIC_BASE_URL", "")
	if got := publicBaseURL(); got != "http://api.example.com" {
		t.Fatalf("expected API_BASE_URL fallback, got %q", got)
	}

	t.Setenv("API_BASE_URL", "")
	if got := publicBaseURL(); got != "http://localhost:9318" {
		t.Fatalf("expected default fallback, got %q", got)
	}

	t.Setenv("PUBLIC_BASE_URL", "http://trailingslash.example.com/")
	if got := publicBaseURL(); got != "http://trailingslash.example.com" {
		t.Fatalf("expected trailing slash trimmed, got %q", got)
	}
}

// The official PKCE S256 test vector from RFC 7636 Appendix B.
func TestOAuthS256CodeChallenge(t *testing.T) {
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	want := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if got := oauthS256CodeChallenge(verifier); got != want {
		t.Fatalf("unexpected challenge: got %q want %q", got, want)
	}
}

func TestExchangeAuthorizationCode(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if r.Header.Get("Accept") != "application/json" {
			t.Errorf("expected Accept: application/json, got %q", r.Header.Get("Accept"))
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form failed: %v", err)
		}
		if r.Form.Get("code") != "auth-code" {
			t.Errorf("unexpected code: %q", r.Form.Get("code"))
		}
		if r.Form.Get("redirect_uri") != "http://127.0.0.1:55331/callback" {
			t.Errorf("unexpected redirect_uri: %q", r.Form.Get("redirect_uri"))
		}
		if r.Form.Get("code_verifier") != "verifier-1" {
			t.Errorf("unexpected code_verifier: %q", r.Form.Get("code_verifier"))
		}
		if r.Form.Get("client_id") != "cid" || r.Form.Get("client_secret") != "csecret" {
			t.Errorf("unexpected client credentials: %q/%q", r.Form.Get("client_id"), r.Form.Get("client_secret"))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "provider-token"})
	}))
	defer ts.Close()

	cfg := &oauthProviderConfig{Name: "google", ClientID: "cid", ClientSecret: "csecret", TokenURL: ts.URL}
	token, err := exchangeAuthorizationCode(cfg, "auth-code", "http://127.0.0.1:55331/callback", "verifier-1")
	if err != nil {
		t.Fatalf("exchange failed: %v", err)
	}
	if token != "provider-token" {
		t.Fatalf("unexpected token: %q", token)
	}
}

func TestExchangeAuthorizationCodeError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
	}))
	defer ts.Close()

	cfg := &oauthProviderConfig{Name: "google", ClientID: "cid", ClientSecret: "csecret", TokenURL: ts.URL}
	if _, err := exchangeAuthorizationCode(cfg, "bad", "http://127.0.0.1:55331/callback", ""); err == nil {
		t.Fatal("expected error for non-200 token response")
	}
}

func TestFetchUserInfoGoogle(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer g-token" {
			t.Errorf("unexpected Authorization: %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sub":"sub-42","email":"User@Example.com","email_verified":true}`))
	}))
	defer ts.Close()

	cfg := &oauthProviderConfig{Name: "google", UserInfoURL: ts.URL}
	info, err := fetchUserInfo(cfg, "g-token")
	if err != nil {
		t.Fatalf("fetch user info failed: %v", err)
	}
	if info.ProviderUserID != "sub-42" || info.Email != "User@Example.com" {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestFetchUserInfoGitHubEmailFallback(t *testing.T) {
	userTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":9001,"login":"octo","email":null}`))
	}))
	defer userTS.Close()

	emailTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"email":"private@x.com","primary":false,"verified":true},{"email":"main@x.com","primary":true,"verified":true}]`))
	}))
	defer emailTS.Close()

	cfg := &oauthProviderConfig{Name: "github", UserInfoURL: userTS.URL, EmailsURL: emailTS.URL}
	info, err := fetchUserInfo(cfg, "h-token")
	if err != nil {
		t.Fatalf("fetch user info failed: %v", err)
	}
	if info.ProviderUserID != "9001" {
		t.Fatalf("unexpected provider user id: %q", info.ProviderUserID)
	}
	if info.Email != "main@x.com" {
		t.Fatalf("expected primary verified email, got %q", info.Email)
	}
}

func TestFetchUserInfoMissingEmail(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sub":"sub-1"}`))
	}))
	defer ts.Close()

	cfg := &oauthProviderConfig{Name: "google", UserInfoURL: ts.URL}
	if _, err := fetchUserInfo(cfg, "g-token"); err == nil {
		t.Fatal("expected error when email missing")
	}
}

// openTestDB opens an in-memory SQLite and creates the minimal OAuth-related table structures (aligned with the community edition users table, without tenant_id).
func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	for _, driverName := range []string{"sqlite", "sqlite3"} {
		db, err := sql.Open(driverName, ":memory:")
		if err != nil {
			continue
		}
		if _, err := db.Exec(`
			CREATE TABLE users (
				user_id TEXT PRIMARY KEY,
				email TEXT UNIQUE NOT NULL,
				hashed_password TEXT NOT NULL
			);
			CREATE TABLE oauth_identities (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				user_id TEXT NOT NULL,
				provider TEXT NOT NULL,
				provider_user_id TEXT NOT NULL,
				email TEXT NOT NULL DEFAULT '',
				UNIQUE(provider, provider_user_id)
			);
		`); err == nil {
			return db
		}
		db.Close()
	}
	t.Skip("no sqlite driver available for tests")
	return nil
}

func TestFindOrCreateUserByIdentity(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	prev := database.DB
	database.DB = db
	defer func() { database.DB = prev }()

	// 1. Create a new user.
	userID1, err := findOrCreateUserByIdentity("google", "sub-1", "Alice@Example.com", true)
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if userID1 == "" {
		t.Fatal("expected non-empty user id")
	}
	var email, hashed string
	if err := db.QueryRow(`SELECT email, hashed_password FROM users WHERE user_id = ?`, userID1).Scan(&email, &hashed); err != nil {
		t.Fatalf("user not persisted: %v", err)
	}
	if email != "alice@example.com" {
		t.Fatalf("expected lowercased email, got %q", email)
	}
	if hashed == "" {
		t.Fatal("expected non-empty placeholder hashed_password")
	}

	// 2. Log in again with the same identity reuses the account.
	userID2, err := findOrCreateUserByIdentity("google", "sub-1", "alice@example.com", true)
	if err != nil {
		t.Fatalf("reuse failed: %v", err)
	}
	if userID2 != userID1 {
		t.Fatalf("expected identity reuse, got %s vs %s", userID1, userID2)
	}

	// 3. Same email, different identity -> bind to the existing account.
	userID3, err := findOrCreateUserByIdentity("github", "9001", "alice@example.com", true)
	if err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	if userID3 != userID1 {
		t.Fatalf("expected email binding to existing user, got %s vs %s", userID1, userID3)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		t.Fatalf("count users failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 user after binding, got %d", count)
	}

	// 4. New email, new identity -> create another user.
	if _, err := findOrCreateUserByIdentity("github", "9002", "bob@example.com", true); err != nil {
		t.Fatalf("second create failed: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		t.Fatalf("count users failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected 2 users, got %d", count)
	}
}

// HuggingFace (2026-12-18): OIDC provider with server-side PKCE, same
// treatment as Google.
func TestAuthorizeOAuthHuggingFaceHasVerifier(t *testing.T) {
	t.Setenv("HUGGINGFACE_CLIENT_ID", "hf-id")
	t.Setenv("HUGGINGFACE_CLIENT_SECRET", "hf-secret")

	sessionID, _ := authorizeViaHandler(t, "huggingface")
	sess, ok := getOAuthSession(sessionID)
	if !ok {
		t.Fatal("session not saved")
	}
	if sess.Provider != "huggingface" || sess.CodeVerifier == "" {
		t.Fatalf("huggingface should use PKCE: %+v", sess)
	}
	found := false
	for _, p := range listConfiguredProviders() {
		if p.Name == "huggingface" {
			found = true
		}
	}
	if !found {
		t.Fatal("huggingface not in configured providers")
	}
}

func TestStartOAuthRedirectsToHuggingFace(t *testing.T) {
	t.Setenv("HUGGINGFACE_CLIENT_ID", "hf-id")
	t.Setenv("HUGGINGFACE_CLIENT_SECRET", "hf-secret")
	t.Setenv("PUBLIC_BASE_URL", "https://SeasAGI.ai")

	sessionID, _ := authorizeViaHandler(t, "huggingface")
	sess, _ := getOAuthSession(sessionID)

	w := performOAuthRequest(StartOAuth, http.MethodGet, "/api/v1/auth/oauth/start?session_id="+sessionID, nil)
	if w.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d: %s", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	if !strings.HasPrefix(loc, "https://huggingface.co/oauth/authorize?") {
		t.Fatalf("unexpected redirect location: %q", loc)
	}
	for _, want := range []string{
		"client_id=hf-id",
		"response_type=code",
		"scope=openid+profile+email",
		"code_challenge_method=S256",
		"code_challenge=" + oauthS256CodeChallenge(sess.CodeVerifier),
		"state=" + sess.State,
	} {
		if !strings.Contains(loc, want) {
			t.Fatalf("redirect missing %q: %q", want, loc)
		}
	}
}

func TestFetchUserInfoHuggingFace(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sub":"hf-user-7","email":"hf@example.com","email_verified":true,"name":"HF User"}`))
	}))
	defer ts.Close()

	cfg := &oauthProviderConfig{Name: "huggingface", UserInfoURL: ts.URL}
	info, err := fetchUserInfo(cfg, "hf-token")
	if err != nil {
		t.Fatalf("fetch user info failed: %v", err)
	}
	if info.ProviderUserID != "hf-user-7" || info.Email != "hf@example.com" {
		t.Fatalf("unexpected info: %+v", info)
	}
}
