package gateway

import (
	"fmt"
	"strings"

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
