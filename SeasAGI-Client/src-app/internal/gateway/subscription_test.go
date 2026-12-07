package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// P2-6: status display and manual refresh for subscription channels.
func TestSubscriptionStatusAndRefresh(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-2","expires_in":3600}`))
	}))
	defer srv.Close()

	svc := &Service{oauthRefresher: providers.NewOAuthTokenRefresher(time.Minute)}
	channel := config.Channel{
		ChannelID:         "ch-sub",
		OAuthRefreshToken: "rt-1",
		OAuthTokenURL:     srv.URL,
	}

	if mode := svc.SubscriptionStatus(channel).Mode; mode != providers.CredentialModeOAuth {
		t.Fatalf("mode = %q, want oauth", mode)
	}

	status, err := svc.RefreshSubscriptionToken(channel)
	if err != nil {
		t.Fatalf("RefreshSubscriptionToken error: %v", err)
	}
	if !status.Cached || status.LastRefreshAt == nil || status.LastError != "" {
		t.Fatalf("unexpected status: %+v", status)
	}

	// Non-subscription channel: refresh must return an explicit error, and status is shown per API Key.
	apiKeyChannel := config.Channel{ChannelID: "ch-key", APIKey: "sk"}
	if _, err := svc.RefreshSubscriptionToken(apiKeyChannel); err == nil {
		t.Fatal("expected error for non-subscription channel")
	}
	if mode := svc.SubscriptionStatus(apiKeyChannel).Mode; mode != providers.CredentialModeAPIKey {
		t.Fatalf("mode = %q, want api_key", mode)
	}
}

// P2-6: on refresh failure the status should carry an error summary, so the front end can indicate why it failed.
func TestRefreshSubscriptionTokenFailureRecorded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "invalid_grant", http.StatusBadRequest)
	}))
	defer srv.Close()

	svc := &Service{oauthRefresher: providers.NewOAuthTokenRefresher(time.Minute)}
	channel := config.Channel{
		ChannelID:         "ch-sub",
		OAuthRefreshToken: "rt-bad",
		OAuthTokenURL:     srv.URL,
	}

	status, err := svc.RefreshSubscriptionToken(channel)
	if err == nil {
		t.Fatal("expected refresh error")
	}
	if status.LastError == "" {
		t.Fatalf("last error not recorded: %+v", status)
	}
	if status.Mode != providers.CredentialModeOAuth {
		t.Fatalf("mode = %q, want oauth", status.Mode)
	}
}
