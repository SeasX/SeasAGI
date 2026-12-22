package auth

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

// withRandFailAfter replaces the random source: the first success calls succeed, later ones fail; restored when the test ends.
func withRandFailAfter(t *testing.T, success int) {
	t.Helper()
	prev := randRead
	calls := 0
	randRead = func(b []byte) (int, error) {
		calls++
		if calls > success {
			return 0, fmt.Errorf("rand failure")
		}
		for i := range b {
			b[i] = byte(i)
		}
		return len(b), nil
	}
	t.Cleanup(func() { randRead = prev })
}

// stubOAuthCalls replaces the external OAuth calls; nil keeps the real implementation.
func stubOAuthCalls(t *testing.T,
	exchange func(*oauthProviderConfig, string, string, string) (string, error),
	fetch func(*oauthProviderConfig, string) (*oauthUserInfo, error),
	find func(string, string, string, bool) (string, error),
) {
	t.Helper()
	prevE, prevF, prevI := exchangeAuthorizationCodeFn, fetchUserInfoFn, findOrCreateUserByIdentityFn
	if exchange != nil {
		exchangeAuthorizationCodeFn = exchange
	}
	if fetch != nil {
		fetchUserInfoFn = fetch
	}
	if find != nil {
		findOrCreateUserByIdentityFn = find
	}
	t.Cleanup(func() {
		exchangeAuthorizationCodeFn = prevE
		fetchUserInfoFn = prevF
		findOrCreateUserByIdentityFn = prevI
	})
}

func TestGetOAuthProvidersHandler(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "g-id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "g-secret")
	t.Setenv("GITHUB_CLIENT_ID", "")
	t.Setenv("GITHUB_CLIENT_SECRET", "")

	w := performOAuthRequest(GetOAuthProviders, http.MethodGet, "/api/v1/auth/oauth/providers", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"name":"google"`) {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestPollOAuthInvalidJSON(t *testing.T) {
	w := performOAuthRequest(PollOAuth, http.MethodPost, "/api/v1/auth/oauth/poll", strings.NewReader(`{`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestCleanupExpiredOAuthSessions(t *testing.T) {
	oldID, freshID := "cleanup-old", "cleanup-fresh"
	saveOAuthSession(&oauthSession{SessionID: oldID, CreatedAt: time.Now().Add(-11 * time.Minute)})
	saveOAuthSession(&oauthSession{SessionID: freshID, CreatedAt: time.Now()})
	cleanupExpiredOAuthSessions()

	if _, ok := getOAuthSession(oldID); ok {
		t.Fatal("expired session should be removed")
	}
	if _, ok := getOAuthSession(freshID); !ok {
		t.Fatal("fresh session should be kept")
	}

	oauthSessionsMu.Lock()
	delete(oauthSessions, freshID)
	oauthSessionsMu.Unlock()
}

func TestAuthorizeOAuthInvalidJSON(t *testing.T) {
	w := performOAuthRequest(AuthorizeOAuth, http.MethodPost, "/api/v1/auth/oauth/authorize", strings.NewReader(`{`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestAuthorizeOAuthRandomTokenError(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "g-id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "g-secret")

	cases := []struct {
		name    string
		success int
	}{
		{"session-id-fails", 0},
		{"state-fails", 1},
		{"pkce-verifier-fails", 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withRandFailAfter(t, tc.success)
			w := performOAuthRequest(AuthorizeOAuth, http.MethodPost, "/api/v1/auth/oauth/authorize",
				strings.NewReader(`{"provider":"google"}`))
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500", w.Code)
			}
		})
	}
}

func TestRandomHexError(t *testing.T) {
	withRandFailAfter(t, 0)
	if _, err := randomHex(8); err == nil {
		t.Fatal("expected randomHex error")
	}
}

func TestStartOAuthGitHub(t *testing.T) {
	t.Setenv("GITHUB_CLIENT_ID", "h-id")
	t.Setenv("GITHUB_CLIENT_SECRET", "h-secret")
	t.Setenv("PUBLIC_BASE_URL", "http://127.0.0.1:9318")

	sessionID, _ := authorizeViaHandler(t, "github")
	w := performOAuthRequest(StartOAuth, http.MethodGet, "/api/v1/auth/oauth/start?session_id="+sessionID, nil)
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	if !strings.HasPrefix(loc, "https://github.com/login/oauth/authorize?") {
		t.Fatalf("unexpected location: %q", loc)
	}
	if !strings.Contains(loc, "scope=read%3Auser+user%3Aemail") {
		t.Fatalf("missing github scope: %q", loc)
	}
}

func TestStartOAuthUnknownProviderSession(t *testing.T) {
	saveOAuthSession(&oauthSession{
		SessionID: "unknown-provider-session", Provider: "microsoft", State: "st", CreatedAt: time.Now(),
	})
	w := performOAuthRequest(StartOAuth, http.MethodGet,
		"/api/v1/auth/oauth/start?session_id=unknown-provider-session", nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if !strings.Contains(w.Body.String(), "auth.oauthUnavailable") {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func pollOAuthSession(t *testing.T, sessionID string) (status, errMsg string) {
	t.Helper()
	w := performOAuthRequest(PollOAuth, http.MethodPost, "/api/v1/auth/oauth/poll",
		strings.NewReader(`{"session_id":"`+sessionID+`"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("poll status = %d: %s", w.Code, w.Body.String())
	}
	var poll struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &poll); err != nil {
		t.Fatalf("unmarshal poll failed: %v", err)
	}
	return poll.Status, poll.Error
}

func TestOAuthCallbackMissingCode(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "g-id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "g-secret")
	sessionID, _ := authorizeViaHandler(t, "google")
	sess, _ := getOAuthSession(sessionID)

	w := performOAuthRequest(OAuthCallback, http.MethodGet,
		"/api/v1/auth/oauth/callback?state="+sess.State, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "auth.oauthPageFailed") {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
	if status, errMsg := pollOAuthSession(t, sessionID); status != "failed" || errMsg != "auth.oauthExchangeFailed" {
		t.Fatalf("unexpected poll: status=%q error=%q", status, errMsg)
	}
}

func TestOAuthCallbackProviderUnavailable(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "g-id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "g-secret")
	sessionID, _ := authorizeViaHandler(t, "google")
	sess, _ := getOAuthSession(sessionID)

	t.Setenv("GOOGLE_CLIENT_ID", "")
	t.Setenv("GOOGLE_CLIENT_SECRET", "")
	w := performOAuthRequest(OAuthCallback, http.MethodGet,
		"/api/v1/auth/oauth/callback?code=abc&state="+sess.State, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "auth.oauthPageFailed") {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
	if status, errMsg := pollOAuthSession(t, sessionID); status != "failed" || errMsg != "auth.oauthUnavailable" {
		t.Fatalf("unexpected poll: status=%q error=%q", status, errMsg)
	}
}

func TestOAuthCallbackExternalErrors(t *testing.T) {
	cases := []struct {
		name       string
		exchange   func(*oauthProviderConfig, string, string, string) (string, error)
		fetch      func(*oauthProviderConfig, string) (*oauthUserInfo, error)
		find       func(string, string, string, bool) (string, error)
		wantErrKey string
	}{
		{
			name:       "exchange-error",
			exchange:   func(*oauthProviderConfig, string, string, string) (string, error) { return "", fmt.Errorf("boom") },
			wantErrKey: "auth.oauthExchangeFailed",
		},
		{
			name:       "userinfo-error",
			exchange:   func(*oauthProviderConfig, string, string, string) (string, error) { return "tok", nil },
			fetch:      func(*oauthProviderConfig, string) (*oauthUserInfo, error) { return nil, fmt.Errorf("boom") },
			wantErrKey: "auth.oauthUserInfoFailed",
		},
		{
			name:     "identity-error",
			exchange: func(*oauthProviderConfig, string, string, string) (string, error) { return "tok", nil },
			fetch: func(*oauthProviderConfig, string) (*oauthUserInfo, error) {
				return &oauthUserInfo{ProviderUserID: "sub", Email: "e@example.com", EmailVerified: true}, nil
			},
			find:       func(string, string, string, bool) (string, error) { return "", fmt.Errorf("boom") },
			wantErrKey: "auth.tokenGenerationFailed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOOGLE_CLIENT_ID", "g-id")
			t.Setenv("GOOGLE_CLIENT_SECRET", "g-secret")
			sessionID, _ := authorizeViaHandler(t, "google")
			sess, _ := getOAuthSession(sessionID)
			stubOAuthCalls(t, tc.exchange, tc.fetch, tc.find)

			w := performOAuthRequest(OAuthCallback, http.MethodGet,
				"/api/v1/auth/oauth/callback?code=abc&state="+sess.State, nil)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d", w.Code)
			}
			if !strings.Contains(w.Body.String(), "auth.oauthPageFailed") {
				t.Fatalf("unexpected body: %s", w.Body.String())
			}
			if status, errMsg := pollOAuthSession(t, sessionID); status != "failed" || errMsg != tc.wantErrKey {
				t.Fatalf("unexpected poll: status=%q error=%q want=%q", status, errMsg, tc.wantErrKey)
			}
		})
	}
}

func TestOAuthCallbackSuccess(t *testing.T) {
	initAuthHandlerDB(t)
	t.Setenv("GOOGLE_CLIENT_ID", "g-id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "g-secret")
	t.Setenv("JWT_SECRET", "oauth-access-secret")
	t.Setenv("JWT_REFRESH_SECRET", "oauth-refresh-secret")

	sessionID, _ := authorizeViaHandler(t, "google")
	sess, _ := getOAuthSession(sessionID)
	stubOAuthCalls(t,
		func(*oauthProviderConfig, string, string, string) (string, error) { return "provider-token", nil },
		func(*oauthProviderConfig, string) (*oauthUserInfo, error) {
			return &oauthUserInfo{ProviderUserID: "sub-success", Email: "Oauth@Example.com", EmailVerified: true}, nil
		},
		nil,
	)

	w := performOAuthRequest(OAuthCallback, http.MethodGet,
		"/api/v1/auth/oauth/callback?code=abc&state="+sess.State, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "auth.oauthPageSuccess") {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}

	// Polling should return completed plus a platform JWT
	w = performOAuthRequest(PollOAuth, http.MethodPost, "/api/v1/auth/oauth/poll",
		strings.NewReader(`{"session_id":"`+sessionID+`"}`))
	var poll struct {
		Status       string `json:"status"`
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &poll); err != nil {
		t.Fatalf("unmarshal poll failed: %v", err)
	}
	if poll.Status != "completed" || poll.AccessToken == "" || poll.RefreshToken == "" {
		t.Fatalf("unexpected poll: %s", w.Body.String())
	}
}

func TestExchangeAuthorizationCodeBranches(t *testing.T) {
	// An invalid URL makes request construction fail
	if _, err := exchangeAuthorizationCode(&oauthProviderConfig{TokenURL: "://bad"}, "code", "uri", ""); err == nil {
		t.Fatal("expected NewRequest error")
	}

	// Invalid JSON
	tsBad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not-json"))
	}))
	defer tsBad.Close()
	if _, err := exchangeAuthorizationCode(&oauthProviderConfig{TokenURL: tsBad.URL}, "code", "uri", ""); err == nil {
		t.Fatal("expected json unmarshal error")
	}

	// Empty access_token
	tsEmpty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer tsEmpty.Close()
	if _, err := exchangeAuthorizationCode(&oauthProviderConfig{TokenURL: tsEmpty.URL}, "code", "uri", ""); err == nil {
		t.Fatal("expected empty access token error")
	}
}

func TestFetchUserInfoErrorBranches(t *testing.T) {
	jsonServer := func(body string, status int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
	}

	t.Run("invalid-url", func(t *testing.T) {
		if _, err := fetchUserInfo(&oauthProviderConfig{Name: "google", UserInfoURL: "://bad"}, "tok"); err == nil {
			t.Fatal("expected NewRequest error")
		}
	})

	t.Run("connection-error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := ts.URL
		ts.Close()
		if _, err := fetchUserInfo(&oauthProviderConfig{Name: "google", UserInfoURL: url}, "tok"); err == nil {
			t.Fatal("expected connection error")
		}
	})

	t.Run("non-200", func(t *testing.T) {
		ts := jsonServer(`{}`, http.StatusInternalServerError)
		defer ts.Close()
		if _, err := fetchUserInfo(&oauthProviderConfig{Name: "google", UserInfoURL: ts.URL}, "tok"); err == nil {
			t.Fatal("expected non-200 error")
		}
	})

	t.Run("google-invalid-json", func(t *testing.T) {
		ts := jsonServer(`not-json`, http.StatusOK)
		defer ts.Close()
		if _, err := fetchUserInfo(&oauthProviderConfig{Name: "google", UserInfoURL: ts.URL}, "tok"); err == nil {
			t.Fatal("expected json error")
		}
	})

	t.Run("google-missing-sub", func(t *testing.T) {
		ts := jsonServer(`{"email":"a@example.com"}`, http.StatusOK)
		defer ts.Close()
		if _, err := fetchUserInfo(&oauthProviderConfig{Name: "google", UserInfoURL: ts.URL}, "tok"); err == nil {
			t.Fatal("expected missing sub error")
		}
	})

	t.Run("github-invalid-json", func(t *testing.T) {
		ts := jsonServer(`not-json`, http.StatusOK)
		defer ts.Close()
		if _, err := fetchUserInfo(&oauthProviderConfig{Name: "github", UserInfoURL: ts.URL}, "tok"); err == nil {
			t.Fatal("expected json error")
		}
	})

	t.Run("github-missing-id", func(t *testing.T) {
		ts := jsonServer(`{"email":"a@example.com"}`, http.StatusOK)
		defer ts.Close()
		if _, err := fetchUserInfo(&oauthProviderConfig{Name: "github", UserInfoURL: ts.URL}, "tok"); err == nil {
			t.Fatal("expected missing id error")
		}
	})

	t.Run("unsupported-provider", func(t *testing.T) {
		ts := jsonServer(`{}`, http.StatusOK)
		defer ts.Close()
		if _, err := fetchUserInfo(&oauthProviderConfig{Name: "weird", UserInfoURL: ts.URL}, "tok"); err == nil {
			t.Fatal("expected unsupported provider error")
		}
	})

	t.Run("github-email-fetch-error", func(t *testing.T) {
		ts := jsonServer(`{"id":1,"email":null}`, http.StatusOK)
		defer ts.Close()
		if _, err := fetchUserInfo(&oauthProviderConfig{Name: "github", UserInfoURL: ts.URL, EmailsURL: "://bad"}, "tok"); err == nil {
			t.Fatal("expected email endpoint error")
		}
	})

	t.Run("github-email-invalid-json", func(t *testing.T) {
		tsUser := jsonServer(`{"id":1,"email":null}`, http.StatusOK)
		defer tsUser.Close()
		tsEmail := jsonServer(`not-json`, http.StatusOK)
		defer tsEmail.Close()
		if _, err := fetchUserInfo(&oauthProviderConfig{Name: "github", UserInfoURL: tsUser.URL, EmailsURL: tsEmail.URL}, "tok"); err == nil {
			t.Fatal("expected email json error")
		}
	})

	t.Run("github-no-verified-email", func(t *testing.T) {
		tsUser := jsonServer(`{"id":1,"email":null}`, http.StatusOK)
		defer tsUser.Close()
		tsEmail := jsonServer(`[{"email":"a@example.com","primary":true,"verified":false}]`, http.StatusOK)
		defer tsEmail.Close()
		if _, err := fetchUserInfo(&oauthProviderConfig{Name: "github", UserInfoURL: tsUser.URL, EmailsURL: tsEmail.URL}, "tok"); err == nil {
			t.Fatal("expected no verified email error")
		}
	})
}

func TestFindOrCreateUserByIdentityErrorBranches(t *testing.T) {
	t.Run("no-database", func(t *testing.T) {
		prev := database.DB
		database.DB = nil
		defer func() { database.DB = prev }()
		if _, err := findOrCreateUserByIdentity("google", "sub", "e@example.com", true); err == nil {
			t.Fatal("expected error without database")
		}
	})

	t.Run("missing-args", func(t *testing.T) {
		initAuthHandlerDB(t)
		if _, err := findOrCreateUserByIdentity("google", "", "e@example.com", true); err == nil {
			t.Fatal("expected error for empty provider user id")
		}
		if _, err := findOrCreateUserByIdentity("google", "sub", "", true); err == nil {
			t.Fatal("expected error for empty email")
		}
	})

	t.Run("random-token-error", func(t *testing.T) {
		initAuthHandlerDB(t)
		withRandFailAfter(t, 0)
		if _, err := findOrCreateUserByIdentity("google", "sub-rand", "rand@example.com", true); err == nil {
			t.Fatal("expected random token error")
		}
	})
}
