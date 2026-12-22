package providers

// PX-16 iteration 19 (2026-12-20): per-vendor refresh failure
// policy and the Claude usage probe. The policy tests drive
// ResolveCredentials against a fake token endpoint reached through
// a transport that rewrites the (real) vendor token URLs to a
// local server, so vendor classification sees production URLs.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func refresherAgainst(t *testing.T, status int, body string) (*OAuthTokenRefresher, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	r := NewOAuthTokenRefresher(time.Minute)
	r.httpClient = &http.Client{Transport: rewriteTransport{target: target}}
	return r, &calls
}

func seedExpiringToken(r *OAuthTokenRefresher, channelID string, lifetime time.Duration) {
	r.SetToken(channelID, &OAuthTokenInfo{
		AccessToken:   "cached-access",
		RefreshToken:  "rt-1",
		ExpiresAt:     time.Now().Add(lifetime),
		TokenType:     "Bearer",
		LastRefreshAt: time.Now().Add(-time.Hour),
	})
}

func TestVendorForTokenURL(t *testing.T) {
	cases := map[string]string{
		"https://platform.claude.com/v1/oauth/token":  VendorClaude,
		"https://auth.openai.com/oauth/token":         VendorCodex,
		"https://oauth2.googleapis.com/token":         VendorGoogle,
		"https://auth.x.ai/oauth2/token":              VendorGrok,
		"https://example.com/token":                   "",
		"":                                            "",
		"https://generativelanguage.googleapis.com/x": "",
	}
	for raw, want := range cases {
		if got := VendorForTokenURL(raw); got != want {
			t.Errorf("VendorForTokenURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestResolveCredentialsClaudeDegradesToCachedOnFailure(t *testing.T) {
	r, calls := refresherAgainst(t, http.StatusInternalServerError, `{"error":"server_error"}`)
	// Inside the refresh margin (so a refresh is attempted) but
	// still inside its real validity window (so degrading is legal).
	seedExpiringToken(r, "ch-claude", 30*time.Second)

	cred, mode, err := r.ResolveCredentials(SubscriptionCredentials{
		ChannelID:    "ch-claude",
		RefreshToken: "rt-1",
		ClientID:     ClaudeOAuthClientID,
		TokenURL:     ClaudeOAuthTokenURL,
	})
	if err != nil {
		t.Fatalf("Claude degrade: err = %v, want the cached token", err)
	}
	if cred != "cached-access" || mode != CredentialModeOAuth {
		t.Fatalf("Claude degrade: got (%q, %q), want the cached OAuth token", cred, mode)
	}
	if calls.Load() != 1 {
		t.Fatalf("token endpoint calls = %d, want 1", calls.Load())
	}

	// Second resolution inside the negative-cache window must not
	// hit the token endpoint again.
	cred, _, err = r.ResolveCredentials(SubscriptionCredentials{
		ChannelID:    "ch-claude",
		RefreshToken: "rt-1",
		ClientID:     ClaudeOAuthClientID,
		TokenURL:     ClaudeOAuthTokenURL,
	})
	if err != nil || cred != "cached-access" {
		t.Fatalf("negative cache: got (%q, %v)", cred, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("negative cache: token endpoint calls = %d, want still 1", calls.Load())
	}
}

func TestResolveCredentialsGrokFailsHardOnFailure(t *testing.T) {
	r, _ := refresherAgainst(t, http.StatusInternalServerError, `{"error":"server_error"}`)
	seedExpiringToken(r, "ch-grok", 30*time.Second)

	_, _, err := r.ResolveCredentials(SubscriptionCredentials{
		ChannelID:    "ch-grok",
		RefreshToken: "rt-1",
		ClientID:     GrokOAuthClientID,
		TokenURL:     GrokOAuthTokenURL,
	})
	if err == nil {
		t.Fatal("Grok policy is fail-hard: want an error, got the cached token")
	}
}

func TestResolveCredentialsCodexDegradesToCachedOnFailure(t *testing.T) {
	r, _ := refresherAgainst(t, http.StatusBadGateway, `{"error":"bad_gateway"}`)
	seedExpiringToken(r, "ch-codex", 30*time.Second)

	cred, mode, err := r.ResolveCredentials(SubscriptionCredentials{
		ChannelID:    "ch-codex",
		RefreshToken: "rt-1",
		ClientID:     CodexOAuthClientID,
		TokenURL:     CodexOAuthTokenURL,
	})
	if err != nil || cred != "cached-access" || mode != CredentialModeOAuth {
		t.Fatalf("Codex degrade: got (%q, %q, %v), want the cached OAuth token", cred, mode, err)
	}
}

func TestResolveCredentialsClaudeExpiredCachedTokenDoesNotDegrade(t *testing.T) {
	r, _ := refresherAgainst(t, http.StatusInternalServerError, `{"error":"server_error"}`)
	// Already past hard expiry: degrading would send a dead token.
	seedExpiringToken(r, "ch-claude", -time.Minute)

	_, _, err := r.ResolveCredentials(SubscriptionCredentials{
		ChannelID:    "ch-claude",
		RefreshToken: "rt-1",
		ClientID:     ClaudeOAuthClientID,
		TokenURL:     ClaudeOAuthTokenURL,
	})
	if err == nil {
		t.Fatal("an expired cached token must not be served as a degrade fallback")
	}
}

func TestFetchClaudeSubscriptionUsage(t *testing.T) {
	var gotAuth, gotBeta, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotBeta = r.Header.Get("anthropic-beta")
		gotUA = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"five_hour": {"utilization": 23.5, "resets_at": "2026-12-20T22:00:00Z"},
			"seven_day": {"utilization": 41, "resets_at": "2026-12-26T00:00:00Z"},
			"seven_day_sonnet": {"utilization": 12, "resets_at": "2026-12-26T00:00:00Z"}
		}`))
	}))
	defer srv.Close()
	old := claudeUsageURL
	claudeUsageURL = srv.URL
	defer func() { claudeUsageURL = old }()

	usage, err := FetchClaudeSubscriptionUsage(context.Background(), "oauth-access-token", nil)
	if err != nil {
		t.Fatalf("probe failed: %v", err)
	}
	if usage.FiveHour == nil || usage.FiveHour.Utilization != 23.5 || usage.FiveHour.ResetsAt != "2026-12-20T22:00:00Z" {
		t.Fatalf("five_hour = %+v", usage.FiveHour)
	}
	if usage.SevenDay == nil || usage.SevenDay.Utilization != 41 {
		t.Fatalf("seven_day = %+v", usage.SevenDay)
	}
	if usage.SevenDaySonnet == nil || usage.SevenDaySonnet.Utilization != 12 {
		t.Fatalf("seven_day_sonnet = %+v", usage.SevenDaySonnet)
	}
	if usage.SevenDayFable != nil {
		t.Fatalf("seven_day_fable = %+v, want nil when unreported", usage.SevenDayFable)
	}
	if gotAuth != "Bearer oauth-access-token" {
		t.Fatalf("Authorization = %q, want the OAuth bearer token", gotAuth)
	}
	if gotBeta != "oauth-2025-04-20" {
		t.Fatalf("anthropic-beta = %q, want the oauth beta", gotBeta)
	}
	if !strings.HasPrefix(gotUA, "claude-code/") {
		t.Fatalf("User-Agent = %q, want the claude-code shape", gotUA)
	}
}

func TestFetchClaudeSubscriptionUsageErrorSanitized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_token","debug":"token was at-SECRET"}`))
	}))
	defer srv.Close()
	old := claudeUsageURL
	claudeUsageURL = srv.URL
	defer func() { claudeUsageURL = old }()

	_, err := FetchClaudeSubscriptionUsage(context.Background(), "at-SECRET", nil)
	if err == nil {
		t.Fatal("want an error for a 401 probe")
	}
	if strings.Contains(err.Error(), "at-SECRET") {
		t.Fatalf("error leaks credential material: %v", err)
	}
}

func TestRefreshErrorBodyIsSanitizedForNonClaudeVendors(t *testing.T) {
	// A token endpoint that echoes submitted material in its
	// error body must not leak it into the refresh error (which
	// lands in the UI status surface).
	r, _ := refresherAgainst(t, http.StatusBadRequest, `{"error":"invalid_grant","echo":"refresh_token=rt-SECRET-material"}`)
	seedExpiringToken(r, "ch-grok2", 30*time.Second)
	_, err := r.RefreshNow("ch-grok2", "rt-SECRET-material", GrokOAuthClientID, "", GrokOAuthTokenURL)
	if err == nil {
		t.Fatal("want a refresh error")
	}
	if strings.Contains(err.Error(), "rt-SECRET-material") {
		t.Fatalf("refresh error leaks endpoint body material: %v", err)
	}
	if status := r.Status("ch-grok2"); strings.Contains(status.LastError, "rt-SECRET-material") {
		t.Fatalf("status LastError leaks endpoint body material: %q", status.LastError)
	}
}

func TestGeminiListModelsUsesBearerInOAuthMode(t *testing.T) {
	var gotAuth, gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotKey = r.Header.Get("x-goog-api-key")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-pro"}]}`))
	}))
	defer srv.Close()
	executor := &GeminiExecutor{}
	_, err := executor.ListModels(context.Background(), &ProviderConfig{
		ProviderType:   "gemini",
		BaseURL:        srv.URL,
		APIKey:         "oauth-access-token",
		CredentialMode: CredentialModeOAuth,
	})
	if err != nil {
		t.Fatalf("ListModels failed: %v", err)
	}
	if gotAuth != "Bearer oauth-access-token" {
		t.Fatalf("Authorization = %q, want the OAuth bearer token", gotAuth)
	}
	if gotKey != "" {
		t.Fatalf("x-goog-api-key = %q, want empty in OAuth mode", gotKey)
	}
}
