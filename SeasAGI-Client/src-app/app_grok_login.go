package main

import (
	"context"
	"fmt"

	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// StartGrokSubscriptionLogin runs the Grok (xAI) subscription OAuth
// login flow (authorization code + PKCE, loopback callback on port
// 56121) for an already-saved channel and writes the resulting
// credentials back through SaveCustomChannel, whose save path puts
// the refresh token in the system keychain. The return value is the
// subscription status only — timestamps and error summaries, never
// token plaintext.
//
// Grok refresh tokens rotate on every refresh, so the stored token
// is single-use by design: the gateway refresher persists each
// rotated value as it arrives. Calls then ride the standard xAI
// endpoint (api.x.ai) with the access token as a Bearer token,
// which xAI accepts for this client; the CLI's own proxy host is
// not used.
func (a *App) StartGrokSubscriptionLogin(channelID string) (providers.OAuthTokenStatus, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return providers.OAuthTokenStatus{}, fmt.Errorf("channel not found")
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	token, err := providers.RunGrokSubscriptionLogin(ctx, providers.GrokLoginOptions{
		OpenBrowser: func(url string) error {
			a.OpenInBrowser(url)
			return nil
		},
	})
	if err != nil {
		return a.gatewaySvc.SubscriptionStatus(ch), err
	}
	ch.AuthType = "oauth"
	ch.OAuthClientID = providers.GrokOAuthClientID
	ch.OAuthTokenURL = providers.GrokOAuthTokenURL
	ch.OAuthRefreshToken = token.RefreshToken
	// xAI's installed-app client is public (PKCE, no secret). Note:
	// SaveCustomChannel preserves a previously saved secret when
	// the field is empty (frontend edits must not clear
	// credentials), so a secret hand-entered on this same channel
	// earlier would still be sent on refresh; a channel dedicated
	// to the Grok subscription never has one, and its refresh sends
	// none.
	ch.OAuthClientSecret = ""
	// Stamp the subscription vendor so channel classification (and
	// the Codex detector's exclusion list) treats this channel as
	// Grok, never as another vendor's subscription.
	if ch.ProviderSpecificConfig == nil {
		ch.ProviderSpecificConfig = map[string]string{}
	}
	ch.ProviderSpecificConfig[providers.SubscriptionVendorConfigKey] = providers.SubscriptionVendorGrok
	if _, err := a.configSvc.SaveCustomChannel(ch); err != nil {
		return a.gatewaySvc.SubscriptionStatus(ch), fmt.Errorf("save Grok subscription credentials: %w", err)
	}
	a.gatewaySvc.SeedSubscriptionToken(ch.ChannelID, token)
	return a.gatewaySvc.SubscriptionStatus(ch), nil
}
