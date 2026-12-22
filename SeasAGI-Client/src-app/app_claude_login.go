package main

import (
	"context"
	"fmt"

	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// StartClaudeSubscriptionLogin runs the Claude subscription OAuth login
// flow (authorization code + PKCE, localhost callback on port 54545) for
// an already-saved channel and writes the resulting credentials back
// through SaveCustomChannel, whose save path puts the refresh token in
// the system keychain. The return value is the subscription status only
// — timestamps and error summaries, never token plaintext.
func (a *App) StartClaudeSubscriptionLogin(channelID string) (providers.OAuthTokenStatus, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return providers.OAuthTokenStatus{}, fmt.Errorf("channel not found")
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	token, err := providers.RunClaudeSubscriptionLogin(ctx, providers.ClaudeLoginOptions{
		OpenBrowser: func(url string) error {
			a.OpenInBrowser(url)
			return nil
		},
	})
	if err != nil {
		return a.gatewaySvc.SubscriptionStatus(ch), err
	}
	ch.AuthType = "oauth"
	ch.OAuthClientID = providers.ClaudeOAuthClientID
	ch.OAuthTokenURL = providers.ClaudeOAuthTokenURL
	ch.OAuthRefreshToken = token.RefreshToken
	// Claude's installed-app client is public (PKCE, no secret). Note:
	// SaveCustomChannel preserves a previously saved secret when the
	// field is empty (frontend edits must not clear credentials); a
	// stale secret is never sent on the Claude JSON refresh path.
	ch.OAuthClientSecret = ""
	if _, err := a.configSvc.SaveCustomChannel(ch); err != nil {
		return a.gatewaySvc.SubscriptionStatus(ch), fmt.Errorf("save Claude subscription credentials: %w", err)
	}
	a.gatewaySvc.SeedSubscriptionToken(ch.ChannelID, token)
	return a.gatewaySvc.SubscriptionStatus(ch), nil
}
