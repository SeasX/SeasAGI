package main

import (
	"context"
	"fmt"

	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// StartCodexSubscriptionLogin runs the Codex subscription OAuth login
// flow (authorization code + PKCE, localhost callback on port 1455) for
// an already-saved channel and writes the resulting credentials back
// through SaveCustomChannel, whose save path puts the refresh token in
// the system keychain. The return value is the subscription status only
// — timestamps and error summaries, never token plaintext.
func (a *App) StartCodexSubscriptionLogin(channelID string) (providers.OAuthTokenStatus, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return providers.OAuthTokenStatus{}, fmt.Errorf("channel not found")
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	token, err := providers.RunCodexSubscriptionLogin(ctx, providers.CodexLoginOptions{
		OpenBrowser: func(url string) error {
			a.OpenInBrowser(url)
			return nil
		},
	})
	if err != nil {
		return a.gatewaySvc.SubscriptionStatus(ch), err
	}
	ch.AuthType = "oauth"
	ch.OAuthClientID = providers.CodexOAuthClientID
	ch.OAuthTokenURL = providers.CodexOAuthTokenURL
	ch.OAuthRefreshToken = token.RefreshToken
	// Codex's installed-app client is public (PKCE, no secret). Note:
	// SaveCustomChannel preserves a previously saved secret when the
	// field is empty (frontend edits must not clear credentials), so a
	// secret hand-entered on this same channel earlier would still be
	// sent on refresh; a channel dedicated to the Codex subscription
	// never has one, and its refresh sends none.
	ch.OAuthClientSecret = ""
	// Stamp the subscription vendor (and the account id from the
	// id_token, when issued) so the executor routes this channel to
	// the Codex backend with the ChatGPT-Account-Id header; same
	// provider-specific-config home as the Gemini project id.
	if ch.ProviderSpecificConfig == nil {
		ch.ProviderSpecificConfig = map[string]string{}
	}
	ch.ProviderSpecificConfig[providers.SubscriptionVendorConfigKey] = providers.SubscriptionVendorCodex
	if token.ChatGPTAccountID != "" {
		ch.ProviderSpecificConfig[providers.CodexAccountIDConfigKey] = token.ChatGPTAccountID
	}
	if _, err := a.configSvc.SaveCustomChannel(ch); err != nil {
		return a.gatewaySvc.SubscriptionStatus(ch), fmt.Errorf("save Codex subscription credentials: %w", err)
	}
	a.gatewaySvc.SeedSubscriptionToken(ch.ChannelID, token)
	return a.gatewaySvc.SubscriptionStatus(ch), nil
}
