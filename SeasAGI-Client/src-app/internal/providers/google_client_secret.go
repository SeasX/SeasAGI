package providers

// Bundled Google installed-app client secrets (2026-12-20
// ruling: bundle the official clients' secrets, environment
// override wins).
//
// Google's token endpoint requires a client secret even for
// desktop (installed-app) OAuth clients, whose secrets Google
// itself treats as non-confidential: they ship inside every copy
// of the official Gemini CLI and Antigravity clients, and the
// other local gateways (CLIProxyAPI, sub2api) bundle them the
// same way. Bundling them here is what makes the Gemini and
// Antigravity login buttons zero-config, like the other vendors.
//
// Resolution order wherever a Google client secret is needed:
// a channel-stored secret first, then the environment override
// (GEMINI_CLI_OAUTH_CLIENT_SECRET /
// ANTIGRAVITY_OAUTH_CLIENT_SECRET, applied by the login
// bindings), then these bundled values. If Google ever rotates
// or revokes one of these clients, the environment override is
// the hotfix path until a release ships the new value.

import "strings"

// GeminiOAuthClientSecret is the Gemini CLI's bundled
// installed-app client secret.
const GeminiOAuthClientSecret = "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"

// AntigravityOAuthClientSecret is the Antigravity client's
// bundled installed-app client secret.
const AntigravityOAuthClientSecret = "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"

// BundledGoogleClientSecret returns the bundled installed-app
// secret for a known Google OAuth client id, or "" when the
// client id is not one of the bundled Google clients.
func BundledGoogleClientSecret(clientID string) string {
	switch strings.TrimSpace(clientID) {
	case GeminiOAuthClientID:
		return GeminiOAuthClientSecret
	case AntigravityOAuthClientID:
		return AntigravityOAuthClientSecret
	}
	return ""
}

// googleClientSecretOrBundled resolves the effective client
// secret for a Google token-endpoint call: the explicit value
// when one is configured, otherwise the bundled secret for the
// client id ("" for non-Google clients).
func googleClientSecretOrBundled(clientID, clientSecret string) string {
	if strings.TrimSpace(clientSecret) != "" {
		return clientSecret
	}
	return BundledGoogleClientSecret(clientID)
}
