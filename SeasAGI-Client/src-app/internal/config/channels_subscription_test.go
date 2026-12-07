package config

import (
	"strings"
	"testing"
)

// P2-6: when editing a subscription-type channel, the frontend does not send OAuth sensitive fields back, so saving must not clear them.
func TestSaveCustomChannelPreservesOAuthCredentialsOnEdit(t *testing.T) {
	svc := newTestService(t)
	store := newToggleCredentialStore()
	svc.secrets = store

	id, err := svc.SaveCustomChannel(Channel{
		ProviderType:      "anthropic",
		DisplayName:       "Claude 订阅",
		BaseURL:           "https://api.anthropic.com",
		OAuthRefreshToken: "rt-1",
		OAuthClientID:     "cid",
		OAuthClientSecret: "sec",
		OAuthTokenURL:     "https://token.example.com/token",
	})
	if err != nil {
		t.Fatalf("create subscription channel: %v", err)
	}

	// Simulate the sanitized object sent back by the frontend: only the display name is changed, with no OAuth sensitive field.
	if _, err := svc.SaveCustomChannel(Channel{
		ChannelID:     id,
		ProviderType:  "anthropic",
		DisplayName:   "Claude 订阅（改）",
		BaseURL:       "https://api.anthropic.com",
		OAuthClientID: "cid",
		OAuthTokenURL: "https://token.example.com/token",
	}); err != nil {
		t.Fatalf("edit subscription channel: %v", err)
	}

	ch, ok := svc.GetChannel(id)
	if !ok {
		t.Fatal("channel missing after edit")
	}
	if ch.OAuthRefreshToken != "rt-1" || ch.OAuthClientSecret != "sec" {
		t.Fatalf("oauth credentials cleared on edit: %+v", ch)
	}
	if v, err := store.GetSecret(oauthRefreshKeyName(id)); err != nil || v != "rt-1" {
		t.Fatalf("keychain refresh token = %q, %v", v, err)
	}

	// The public list still does not expose sensitive fields.
	public, err := svc.ListChannelsPublic()
	if err != nil {
		t.Fatalf("ListChannelsPublic: %v", err)
	}
	if len(public) != 1 || public[0].OAuthClientID != "cid" || public[0].AuthType != "oauth" {
		t.Fatalf("unexpected public channel: %+v", public)
	}
}

// P2-6: the token endpoint and refresh token must be configured as a pair.
func TestSaveCustomChannelRejectsIncompleteOAuth(t *testing.T) {
	cases := []struct {
		name    string
		channel Channel
		want    string
	}{
		{
			name: "endpoint without refresh token",
			channel: Channel{
				ProviderType:  "openai",
				DisplayName:   "缺 refresh token",
				BaseURL:       "https://api.openai.com",
				OAuthTokenURL: "https://token.example.com/token",
			},
			want: "oauth_refresh_token",
		},
		{
			name: "refresh token without endpoint",
			channel: Channel{
				ProviderType:      "openai",
				DisplayName:       "缺 token endpoint",
				BaseURL:           "https://api.openai.com",
				OAuthRefreshToken: "rt-1",
			},
			want: "oauth_token_url",
		},
		{
			name: "non-https token endpoint",
			channel: Channel{
				ProviderType:      "openai",
				DisplayName:       "明文端点",
				BaseURL:           "https://api.openai.com",
				OAuthRefreshToken: "rt-1",
				OAuthTokenURL:     "http://token.example.com/token",
			},
			want: "oauth_token_url",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := newTestService(t)
			svc.secrets = newToggleCredentialStore()
			_, err := svc.SaveCustomChannel(tc.channel)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}
