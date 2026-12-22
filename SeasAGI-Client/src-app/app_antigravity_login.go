package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// antigravityClientSecretEnv supplies the Antigravity installed-app
// client secret when the channel itself does not carry one. Google
// requires the secret at the token endpoint for this client.
// Resolution order (2026-12-20 ruling): the channel's stored secret,
// then this environment override, then the bundled official
// installed-app secret in the providers package.
const antigravityClientSecretEnv = "ANTIGRAVITY_OAUTH_CLIENT_SECRET"

// StartAntigravitySubscriptionLogin runs the Antigravity subscription
// OAuth login flow (authorization code + PKCE, localhost callback on
// port 51121) for an already-saved channel and writes the resulting
// credentials back through SaveCustomChannel, whose save path puts the
// refresh token in the system keychain. After the exchange it
// best-effort discovers the account's Code Assist project (the
// Antigravity backend is project-scoped) and stores it in the
// channel's provider-specific config. The return value is the
// subscription status only — never token plaintext.
func (a *App) StartAntigravitySubscriptionLogin(channelID string) (providers.OAuthTokenStatus, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return providers.OAuthTokenStatus{}, fmt.Errorf("channel not found")
	}
	secret := strings.TrimSpace(ch.OAuthClientSecret)
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv(antigravityClientSecretEnv))
	}
	if secret == "" {
		secret = providers.AntigravityOAuthClientSecret
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	result, err := providers.RunAntigravitySubscriptionLogin(ctx, providers.AntigravityLoginOptions{
		ClientSecret: secret,
		OpenBrowser: func(url string) error {
			a.OpenInBrowser(url)
			return nil
		},
	})
	if err != nil {
		return a.gatewaySvc.SubscriptionStatus(ch), err
	}
	ch.AuthType = "oauth"
	// Stamp the subscription vendor so the executors route this
	// channel to the Antigravity flavor of the Code Assist host no
	// matter which provider type the channel was created with.
	if ch.ProviderSpecificConfig == nil {
		ch.ProviderSpecificConfig = map[string]string{}
	}
	ch.ProviderSpecificConfig[providers.SubscriptionVendorConfigKey] = providers.SubscriptionVendorAntigravity
	ch.OAuthClientID = providers.AntigravityOAuthClientID
	ch.OAuthTokenURL = providers.AntigravityOAuthTokenURL
	if secret != "" {
		ch.OAuthClientSecret = secret
	}
	// Google may omit the refresh token on re-consent; keep the stored
	// one rather than wiping it.
	effectiveRefresh := result.Token.RefreshToken
	if effectiveRefresh == "" {
		effectiveRefresh = ch.OAuthRefreshToken
	}
	ch.OAuthRefreshToken = effectiveRefresh
	if result.ProjectID != "" {
		if ch.ProviderSpecificConfig == nil {
			ch.ProviderSpecificConfig = map[string]string{}
		}
		ch.ProviderSpecificConfig["antigravity_project_id"] = result.ProjectID
		if result.TierID != "" {
			ch.ProviderSpecificConfig["antigravity_tier"] = result.TierID
		}
	} else if ch.ProviderSpecificConfig != nil {
		// No project from this login: a project id left over from
		// an earlier login (possibly a different account) would
		// route this channel's calls into the wrong project.
		delete(ch.ProviderSpecificConfig, "antigravity_project_id")
		delete(ch.ProviderSpecificConfig, "antigravity_tier")
	}
	if _, err := a.configSvc.SaveCustomChannel(ch); err != nil {
		return a.gatewaySvc.SubscriptionStatus(ch), fmt.Errorf("save Antigravity subscription credentials: %w", err)
	}
	seed := *result.Token
	seed.RefreshToken = effectiveRefresh
	a.gatewaySvc.SeedSubscriptionToken(ch.ChannelID, &seed)
	return a.gatewaySvc.SubscriptionStatus(ch), nil
}
