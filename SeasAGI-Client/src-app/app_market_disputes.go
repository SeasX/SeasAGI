package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// Token Market dispute + evidence-pack bindings (P1 reconciliation):
// disputes v2 (file, read back, seller respond), the frozen evidence
// packs of a grant's subscription (list + download), and the seller's
// itemised payout detail. All calls go through the same platform-call
// pattern as app_market_bills.go; providerView selects the
// seller-scoped routes where the contract has a mirror.

// disputePath builds the platform path for one dispute of a grant.
func disputePath(grantID string, providerView bool, disputeID string) string {
	return grantScopedPath(grantID, providerView, "/disputes/"+url.PathEscape(disputeID))
}

// createDisputePayload shapes the dispute-create body: the request id
// list is omitted when empty (the platform treats absent as []).
func createDisputePayload(claimedAmountUSD float64, periodStart, periodEnd string, requestIDs []string, reason, detail string) map[string]any {
	payload := map[string]any{
		"claimed_amount_usd": claimedAmountUSD,
		"period_start":       periodStart,
		"period_end":         periodEnd,
		"reason":             reason,
		"detail":             detail,
	}
	if len(requestIDs) > 0 {
		payload["request_ids"] = requestIDs
	}
	return payload
}

// CreateGrantDispute files a dispute as the grant's buyer. The
// platform decides the window: filed within 72h after the contested
// settlement the dispute opens directly; later filings come back in
// the pending_acceptance state until an admin accepts them.
func (a *App) CreateGrantDispute(grantID string, claimedAmountUSD float64, periodStart, periodEnd string, requestIDs []string, reason, detail string) (map[string]any, error) {
	body, err := json.Marshal(createDisputePayload(claimedAmountUSD, periodStart, periodEnd, requestIDs, reason, detail))
	if err != nil {
		return nil, err
	}
	return a.platformData(http.MethodPost, grantScopedPath(grantID, false, "/disputes"), body)
}

// normalizeListPayload folds a platform list payload into the
// {"items": [...]} shape the frontend wrappers read: a bare JSON
// array becomes the items, an object passes through untouched, and
// an absent payload yields an empty list.
func normalizeListPayload(raw json.RawMessage) map[string]any {
	if len(raw) == 0 || string(raw) == "null" {
		return map[string]any{"items": []any{}}
	}
	var arr []any
	if err := json.Unmarshal(raw, &arr); err == nil {
		return map[string]any{"items": arr}
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err == nil && obj != nil {
		return obj
	}
	return map[string]any{"items": []any{}}
}

// platformListData is platformData for list endpoints whose data
// payload may be a bare array instead of an object.
func (a *App) platformListData(method, path string) (map[string]any, error) {
	status, respBody, err := a.authSvc.DoPlatformRequest(method, path, nil)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Data  json.RawMessage `json:"data"`
		Error string          `json:"error"`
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
	return normalizeListPayload(envelope.Data), nil
}

// ListGrantDisputes returns the disputes of one grant for the
// caller's side (buyer view: my filings; provider view: filings
// against my grants), including status, claimed amount, the seller
// response and the resolution once decided.
func (a *App) ListGrantDisputes(grantID string, providerView bool) (map[string]any, error) {
	return a.platformListData(http.MethodGet, grantScopedPath(grantID, providerView, "/disputes"))
}

// GetGrantDispute returns one dispute of a grant for the caller's
// side.
func (a *App) GetGrantDispute(grantID string, providerView bool, disputeID string) (map[string]any, error) {
	return a.platformData(http.MethodGet, disputePath(grantID, providerView, disputeID), nil)
}

// RespondGrantDispute records the seller's response to a dispute.
// The platform keeps one response slot; responding again overwrites
// it and re-stamps the response time.
func (a *App) RespondGrantDispute(grantID, disputeID, response string) (map[string]any, error) {
	body, err := json.Marshal(map[string]any{"response": response})
	if err != nil {
		return nil, err
	}
	path := "/token-market/provider/grants/" + grantID + "/disputes/" + url.PathEscape(disputeID) + "/respond"
	return a.platformData(http.MethodPost, path, body)
}

// ListEvidencePacks returns the frozen evidence packs of the
// subscription behind a grant, newest first: period, row count,
// totals and the three-way reconciliation status recorded at
// settlement time.
func (a *App) ListEvidencePacks(grantID string, providerView bool) (map[string]any, error) {
	return a.platformListData(http.MethodGet, grantScopedPath(grantID, providerView, "/evidence-packs"))
}

// evidencePackDownloadPath builds the pack download path; any format
// other than csv falls back to json, matching the platform.
func evidencePackDownloadPath(grantID string, providerView bool, packID, format string) string {
	if format != "csv" {
		format = "json"
	}
	return grantScopedPath(grantID, providerView, "/evidence-packs/"+url.PathEscape(packID)+"/download") + "?format=" + format
}

// DownloadEvidencePack fetches one evidence pack in the requested
// format and returns its raw content plus the filename and mime type
// the frontend saves it under (the download endpoint answers with the
// document itself, not the platform envelope).
func (a *App) DownloadEvidencePack(grantID string, providerView bool, packID, format string) (map[string]any, error) {
	if format != "csv" {
		format = "json"
	}
	status, respBody, err := a.authSvc.DoPlatformRequest(http.MethodGet, evidencePackDownloadPath(grantID, providerView, packID, format), nil)
	if err != nil {
		return nil, err
	}
	if status >= 400 {
		var envelope struct {
			Error string `json:"error"`
		}
		if len(respBody) > 0 {
			_ = json.Unmarshal(respBody, &envelope)
		}
		if envelope.Error != "" {
			return nil, fmt.Errorf("%s", envelope.Error)
		}
		return nil, fmt.Errorf("platform request failed: HTTP %d", status)
	}
	mime := "application/json"
	if format == "csv" {
		mime = "text/csv"
	}
	return map[string]any{
		"content":  string(respBody),
		"filename": "evidence-pack-" + packID + "." + format,
		"format":   format,
		"mime":     mime,
	}, nil
}

// GetPayoutItemDetail returns the seller's itemised view of one
// payout item: the stored gross / relay fee / pre-offset net plus
// every settlement adjustment booked against it and the net amount
// actually credited, so item and wallet can be reconciled.
func (a *App) GetPayoutItemDetail(itemID string) (map[string]any, error) {
	return a.platformData(http.MethodGet, "/token-market/provider/payout-items/"+url.PathEscape(itemID), nil)
}
