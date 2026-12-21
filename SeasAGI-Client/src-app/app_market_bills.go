package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Token Market bill bindings (P0 reconciliation): the Go backend
// attaches the platform token and calls the platform API — the same
// platform-call pattern as PlatformRequest — so the frontend never
// holds the token. providerView selects the seller-scoped routes
// (/token-market/provider/grants/...) instead of the buyer-scoped
// ones (/token-market/grants/...).

// grantScopedPath builds the platform path for one grant, honoring
// the buyer/seller view.
func grantScopedPath(grantID string, providerView bool, suffix string) string {
	if providerView {
		return "/token-market/provider/grants/" + grantID + suffix
	}
	return "/token-market/grants/" + grantID + suffix
}

// platformData performs one platform call and returns the decoded
// "data" payload of the platform envelope; platform HTTP errors are
// surfaced as Go errors carrying the platform's error message.
func (a *App) platformData(method, path string, body []byte) (map[string]any, error) {
	status, respBody, err := a.authSvc.DoPlatformRequest(method, path, body)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
	}
	if len(respBody) > 0 {
		_ = json.Unmarshal(respBody, &envelope)
	}
	if status >= 400 {
		if envelope.Error != "" {
			return nil, fmt.Errorf("%s", envelope.Error)
		}
		return nil, fmt.Errorf("platform request failed: HTTP %d", status)
	}
	if envelope.Data == nil {
		return map[string]any{}, nil
	}
	return envelope.Data, nil
}

// GetGrantUsageRequests returns one page of per-request ledger rows
// for a grant (P0 drill-down): each row carries the request id,
// tokens, charged and waived amounts, and the outcome fields
// (upstream status, error class, fault, attestation) both sides
// reconcile against. Empty query fields are omitted.
func (a *App) GetGrantUsageRequests(grantID string, providerView bool, window string, limit, offset int, model, errorClass string) (map[string]any, error) {
	q := url.Values{}
	if strings.TrimSpace(window) != "" {
		q.Set("window", window)
	}
	if limit > 0 {
		q.Set("limit", fmt.Sprint(limit))
	}
	if offset > 0 {
		q.Set("offset", fmt.Sprint(offset))
	}
	if strings.TrimSpace(model) != "" {
		q.Set("model", model)
	}
	if strings.TrimSpace(errorClass) != "" {
		q.Set("error_class", errorClass)
	}
	path := grantScopedPath(grantID, providerView, "/usage/requests")
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	return a.platformData(http.MethodGet, path, nil)
}

// GetGrantActivity returns the user-scoped three-way comparison for
// one grant (platform ledger vs buyer activity reports vs seller
// activity reports), the same classification the admin view uses.
func (a *App) GetGrantActivity(grantID string, providerView bool) (map[string]any, error) {
	return a.platformData(http.MethodGet, grantScopedPath(grantID, providerView, "/activity"), nil)
}

// ReconcileGrant runs an on-demand reconciliation for one grant over
// the given RFC3339 window; empty bounds let the platform apply its
// default window (last 30 days, capped at 90). The result reports
// matched or diverged per model across ledger, buyer and seller.
func (a *App) ReconcileGrant(grantID string, providerView bool, windowStart, windowEnd string) (map[string]any, error) {
	payload := map[string]any{}
	if strings.TrimSpace(windowStart) != "" {
		payload["window_start"] = windowStart
	}
	if strings.TrimSpace(windowEnd) != "" {
		payload["window_end"] = windowEnd
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return a.platformData(http.MethodPost, grantScopedPath(grantID, providerView, "/reconcile"), body)
}
