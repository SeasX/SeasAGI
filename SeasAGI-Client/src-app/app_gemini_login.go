package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// geminiClientSecretEnv supplies the Gemini CLI installed-app client
// secret when the channel itself does not carry one. Google requires
// the secret at the token endpoint for this client. Resolution order
// (2026-12-20 ruling): the channel's stored secret, then this
// environment override, then the bundled official installed-app
// secret in the providers package.
const geminiClientSecretEnv = "GEMINI_CLI_OAUTH_CLIENT_SECRET"

// StartGeminiSubscriptionLogin runs the Gemini subscription OAuth login
// flow (authorization code + PKCE, localhost callback on port 8085) for
// an already-saved channel and writes the resulting credentials back
// through SaveCustomChannel, whose save path puts the refresh token in
// the system keychain. After the exchange it best-effort discovers the
// account's Code Assist project (enterprise subscriptions need it;
// personal Google One accounts do not) and stores it in the channel's
// provider-specific config. The return value is the subscription
// status only — never token plaintext.
func (a *App) StartGeminiSubscriptionLogin(channelID string, mode string) (providers.OAuthTokenStatus, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return providers.OAuthTokenStatus{}, fmt.Errorf("channel not found")
	}
	// The UI offers all three Google forms; ai_studio is an API-key
	// channel and never reaches this binding. Empty mode means the
	// personal-account form.
	switch mode {
	case "", providers.GeminiModeGoogleOne:
		mode = providers.GeminiModeGoogleOne
	case providers.GeminiModeCodeAssist:
	default:
		return providers.OAuthTokenStatus{}, fmt.Errorf("unknown Gemini login mode %q", mode)
	}
	secret := strings.TrimSpace(ch.OAuthClientSecret)
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv(geminiClientSecretEnv))
	}
	if secret == "" {
		secret = providers.GeminiOAuthClientSecret
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	result, err := providers.RunGeminiSubscriptionLogin(ctx, providers.GeminiLoginOptions{
		Mode:         mode,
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
	// channel's calls by credential mode (Code Assist envelope when
	// a project was discovered, Bearer on the standard endpoint for
	// personal accounts); same stamp the Codex login leaves.
	if ch.ProviderSpecificConfig == nil {
		ch.ProviderSpecificConfig = map[string]string{}
	}
	ch.ProviderSpecificConfig[providers.SubscriptionVendorConfigKey] = providers.SubscriptionVendorGemini
	ch.OAuthClientID = providers.GeminiOAuthClientID
	ch.OAuthTokenURL = providers.GeminiOAuthTokenURL
	if secret != "" {
		ch.OAuthClientSecret = secret
	}
	// Google may omit the refresh token on re-consent; keep the stored
	// one rather than wiping it (an empty field would preserve it on
	// save anyway, but the seed below needs the effective value).
	effectiveRefresh := result.Token.RefreshToken
	if effectiveRefresh == "" {
		effectiveRefresh = ch.OAuthRefreshToken
	}
	ch.OAuthRefreshToken = effectiveRefresh
	if result.ProjectID != "" {
		if ch.ProviderSpecificConfig == nil {
			ch.ProviderSpecificConfig = map[string]string{}
		}
		ch.ProviderSpecificConfig["code_assist_project_id"] = result.ProjectID
		if result.TierID != "" {
			ch.ProviderSpecificConfig["code_assist_tier"] = result.TierID
		}
	} else if ch.ProviderSpecificConfig != nil {
		// No project from this login (personal account, or a
		// different account whose discovery came back empty): a
		// project id left over from an earlier login would route
		// this channel's calls into the wrong project's envelope.
		delete(ch.ProviderSpecificConfig, "code_assist_project_id")
		delete(ch.ProviderSpecificConfig, "code_assist_tier")
	}
	if _, err := a.configSvc.SaveCustomChannel(ch); err != nil {
		return a.gatewaySvc.SubscriptionStatus(ch), fmt.Errorf("save Gemini subscription credentials: %w", err)
	}
	seed := *result.Token
	seed.RefreshToken = effectiveRefresh
	a.gatewaySvc.SeedSubscriptionToken(ch.ChannelID, &seed)
	return a.gatewaySvc.SubscriptionStatus(ch), nil
}
