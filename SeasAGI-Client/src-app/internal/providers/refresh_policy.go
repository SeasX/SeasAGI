package providers

// Per-vendor refresh failure policy (PX-16 iteration 19,
// 2026-12-20). What to do when a subscription token refresh fails
// is not one-size-fits-all: the vendors' own gateway behaviour
// splits into two camps (verified against the sub2api gateway
// sources and the pathway parameter notes, journey doc section
// 7.9):
//
//   - Claude and Codex degrade: keep serving the still-valid
//     cached access token and try the refresh again later. Their
//     refresh tokens are effectively single-use/rotating, so a
//     hard failure on every transient error would strand the
//     channel even though the access token still works.
//   - Google (Gemini / Antigravity) and Grok fail hard: surface
//     the error. Google's refresh semantics give no degraded
//     mode, and Grok rotates the refresh token on every refresh,
//     so silently reusing state risks masking a revoked grant.
//
// Unknown vendors fail hard: reusing a token after a failed
// refresh without evidence the vendor tolerates it can mask a
// revocation.
//
// Claude additionally gets a failure negative cache (one minute,
// the value the reference gateway uses): after a failed refresh,
// do not hammer the token endpoint again within the window when a
// still-valid cached token can serve.

import (
	"net/url"
	"strings"
	"time"
)

// Subscription vendors, as classified from the token endpoint.
const (
	VendorClaude = "claude"
	VendorCodex  = "codex"
	VendorGoogle = "google"
	VendorGrok   = "grok"
)

// claudeRefreshFailureCache is how long a failed Claude refresh
// suppresses further refresh attempts while a valid cached token
// exists.
const claudeRefreshFailureCache = time.Minute

// VendorForTokenURL classifies a token endpoint URL into a
// subscription vendor. The token URL is the one piece of vendor
// identity every OAuth channel already carries, so no new channel
// field is needed. Returns "" for anything unrecognized.
func VendorForTokenURL(tokenURL string) string {
	u, err := url.Parse(strings.TrimSpace(tokenURL))
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Host) {
	case "platform.claude.com", "claude.com", "api.anthropic.com":
		return VendorClaude
	case "auth.openai.com":
		return VendorCodex
	case "oauth2.googleapis.com", "accounts.google.com":
		return VendorGoogle
	case "auth.x.ai":
		return VendorGrok
	}
	return ""
}

// refreshDegradesToCached reports whether a failed refresh for
// this token endpoint may fall back to the cached access token
// (while that token is still inside its real validity window).
func refreshDegradesToCached(tokenURL string) bool {
	switch VendorForTokenURL(tokenURL) {
	case VendorClaude, VendorCodex:
		return true
	}
	return false
}

// cachedTokenStillValid reports whether a cached token can still
// serve traffic right now: present and not past its hard expiry
// (the refresh safety margin does not apply here — degrading is
// precisely about the margin window).
func cachedTokenStillValid(token *OAuthTokenInfo) bool {
	return token != nil && token.AccessToken != "" && time.Until(token.ExpiresAt) > 0
}
