package gateway

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// hasSubscriptionOAuth reports whether the channel is accessed via a subscription account (OAuth/refresh_token).
func hasSubscriptionOAuth(channel config.Channel) bool {
	return strings.TrimSpace(channel.OAuthRefreshToken) != "" && strings.TrimSpace(channel.OAuthTokenURL) != ""
}

// SubscriptionStatus returns the channel's subscription credential status (P2-6): only timestamps and error summaries, never any token/secret.
func (s *Service) SubscriptionStatus(channel config.Channel) providers.OAuthTokenStatus {
	status := s.oauthRefresher.Status(channel.ChannelID)
	switch {
	case hasSubscriptionOAuth(channel):
		status.Mode = providers.CredentialModeOAuth
	case channel.APIKey != "" || len(channel.APIKeys) > 0:
		status.Mode = providers.CredentialModeAPIKey
	default:
		status.Mode = providers.CredentialModeNone
	}
	return status
}

// SeedSubscriptionToken caches a freshly obtained subscription token
// (e.g. right after an OAuth login flow) so the next request uses it
// instead of immediately refreshing. Token plaintext stays in memory.
func (s *Service) SeedSubscriptionToken(channelID string, token *providers.OAuthTokenInfo) {
	if s.oauthRefresher != nil && token != nil {
		s.oauthRefresher.SetToken(channelID, token)
	}
}

// RefreshSubscriptionToken forces a refresh of the subscription account token (used by the UI "refresh now" button and for troubleshooting).
func (s *Service) RefreshSubscriptionToken(channel config.Channel) (providers.OAuthTokenStatus, error) {
	if !hasSubscriptionOAuth(channel) {
		return s.SubscriptionStatus(channel), fmt.Errorf("通道 %s 未配置订阅账户（OAuth）凭据", channel.ChannelID)
	}
	refreshToken := channel.OAuthRefreshToken
	if cached := s.oauthRefresher.GetToken(channel.ChannelID); cached != nil && cached.RefreshToken != "" {
		refreshToken = cached.RefreshToken
	}
	if _, err := s.oauthRefresher.RefreshNow(
		channel.ChannelID,
		refreshToken,
		channel.OAuthClientID,
		channel.OAuthClientSecret,
		channel.OAuthTokenURL,
	); err != nil {
		return s.SubscriptionStatus(channel), err
	}
	return s.SubscriptionStatus(channel), nil
}

// SubscriptionUsage probes the channel's subscription plan
// windows (PX-16 iteration 19). Only Claude channels expose a
// probe endpoint today; other vendors return an explicit error
// rather than a guessed number. The access token is resolved
// through the same refresher path as live traffic and never
// leaves this layer — the caller gets window percentages and
// reset times only.
func (s *Service) SubscriptionUsage(ctx context.Context, channel config.Channel) (*providers.SubscriptionUsage, error) {
	if !hasSubscriptionOAuth(channel) {
		return nil, fmt.Errorf("channel %s has no subscription (OAuth) credentials", channel.ChannelID)
	}
	if providers.VendorForTokenURL(channel.OAuthTokenURL) != providers.VendorClaude {
		return nil, fmt.Errorf("usage probing is only available for Claude subscription channels for now")
	}
	refreshToken := channel.OAuthRefreshToken
	if cached := s.oauthRefresher.GetToken(channel.ChannelID); cached != nil && cached.RefreshToken != "" {
		refreshToken = cached.RefreshToken
	}
	accessToken, err := s.oauthRefresher.EnsureValidToken(
		channel.ChannelID,
		refreshToken,
		channel.OAuthClientID,
		channel.OAuthClientSecret,
		channel.OAuthTokenURL,
	)
	if err != nil {
		return nil, err
	}
	// EnsureValidToken degrades to the cached token on refresh
	// failure — including one past its hard expiry. Probing with
	// a dead token would surface a misleading usage-endpoint
	// error, so check the expiry here and name the real cause.
	if cached := s.oauthRefresher.GetToken(channel.ChannelID); cached != nil && cached.AccessToken == accessToken && time.Until(cached.ExpiresAt) <= 0 {
		return nil, fmt.Errorf("subscription token refresh failed and the cached token has expired; sign in to the channel again")
	}
	return providers.FetchClaudeSubscriptionUsage(ctx, accessToken, nil)
}
