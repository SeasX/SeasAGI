package providers

// Subscription quota-window probing (PX-16 iteration 19,
// 2026-12-20), Anthropic first.
//
// Claude subscription accounts expose their plan windows at
// GET https://api.anthropic.com/api/oauth/usage with the OAuth
// access token: a 5-hour window, a 7-day window, and per-model
// 7-day windows (Sonnet, Fable), each as a utilization percentage
// plus a reset timestamp. The endpoint and response shape were
// cross-checked against the sub2api gateway sources on
// 2026-12-20; the request carries the oauth beta header and the
// Claude Code user agent, like the fetcher those sources ship.
//
// Sellers need this number: it is the upstream window a listing's
// total pool is carved from (the owner-reserve share in PX-14 is
// a fraction of it). Other vendors are not probed yet — Codex
// windows ride response headers and Grok's are passive too; no
// endpoint is guessed here.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// claudeUsageURL is a var so tests can point the probe at a local
// server.
var claudeUsageURL = "https://api.anthropic.com/api/oauth/usage"

// claudeUsageUserAgent mirrors the value the verified usage
// fetcher sends.
const claudeUsageUserAgent = "claude-code/2.1.7"

// SubscriptionUsageWindow is one plan window: how much of it is
// used, and when it resets.
type SubscriptionUsageWindow struct {
	Utilization float64 `json:"utilization"`
	ResetsAt    string  `json:"resets_at,omitempty"`
}

// SubscriptionUsage is a quota snapshot for one subscription
// channel. Windows the vendor did not report stay nil.
type SubscriptionUsage struct {
	FiveHour       *SubscriptionUsageWindow `json:"five_hour,omitempty"`
	SevenDay       *SubscriptionUsageWindow `json:"seven_day,omitempty"`
	SevenDaySonnet *SubscriptionUsageWindow `json:"seven_day_sonnet,omitempty"`
	SevenDayFable  *SubscriptionUsageWindow `json:"seven_day_fable,omitempty"`
	FetchedAt      time.Time                `json:"fetched_at"`
}

// FetchClaudeSubscriptionUsage probes the Claude plan windows with
// a subscription access token. Errors are sanitized the same way
// as the login flow's: status plus a plain OAuth error code, never
// a response body that could echo credential material.
func FetchClaudeSubscriptionUsage(ctx context.Context, accessToken string, httpClient *http.Client) (*SubscriptionUsage, error) {
	if accessToken == "" {
		return nil, fmt.Errorf("usage probe: no access token")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, claudeUsageURL, nil)
	if err != nil {
		return nil, fmt.Errorf("usage probe: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("User-Agent", claudeUsageUserAgent)

	client := httpClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("usage probe: request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("usage probe: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, sanitizeOAuthError(resp.StatusCode, body)
	}
	var usage SubscriptionUsage
	if err := json.Unmarshal(body, &usage); err != nil {
		return nil, fmt.Errorf("usage probe: undecodable response (HTTP %d)", resp.StatusCode)
	}
	usage.FetchedAt = time.Now()
	return &usage, nil
}
