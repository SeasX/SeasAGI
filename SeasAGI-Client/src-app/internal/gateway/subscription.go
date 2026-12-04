package gateway

import (
	"fmt"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// hasSubscriptionOAuth 判断通道是否以订阅账户（OAuth/refresh_token）方式接入。
func hasSubscriptionOAuth(channel config.Channel) bool {
	return strings.TrimSpace(channel.OAuthRefreshToken) != "" && strings.TrimSpace(channel.OAuthTokenURL) != ""
}

// SubscriptionStatus 返回通道的订阅凭据状态（P2-6）：只含时间与错误摘要，不含任何令牌/密钥。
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

// RefreshSubscriptionToken 强制刷新订阅账户令牌（供 UI「立即刷新」按钮与排障使用）。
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
