package main

import (
	"encoding/json"
	"testing"
)

// P1 request shaping: the dispute create body must carry the claimed
// amount, the period and the texts verbatim, and must omit the
// request id list entirely when nothing was picked (the platform
// treats an absent list as []).
func TestCreateDisputePayloadShaping(t *testing.T) {
	p := createDisputePayload(12.5, "2026-12-01T00:00:00Z", "2026-12-08T00:00:00Z", nil, "short delivery", "only 3 of 10 USD arrived")
	if _, ok := p["request_ids"]; ok {
		t.Fatal("request_ids must be omitted when empty")
	}
	if p["claimed_amount_usd"] != 12.5 || p["period_start"] != "2026-12-01T00:00:00Z" || p["period_end"] != "2026-12-08T00:00:00Z" {
		t.Fatalf("period/amount fields wrong: %v", p)
	}
	if p["reason"] != "short delivery" || p["detail"] != "only 3 of 10 USD arrived" {
		t.Fatalf("reason/detail fields wrong: %v", p)
	}

	p = createDisputePayload(0, "2026-12-01T00:00:00Z", "2026-12-02T00:00:00Z", []string{"req_a", "req_b"}, "", "")
	ids, ok := p["request_ids"].([]string)
	if !ok || len(ids) != 2 || ids[0] != "req_a" || ids[1] != "req_b" {
		t.Fatalf("request_ids not carried through: %v", p["request_ids"])
	}
	if body, err := json.Marshal(p); err != nil || len(body) == 0 {
		t.Fatalf("payload must marshal: %v", err)
	}
}

// The buyer and provider mirrors must scope the same dispute under
// their own route trees.
func TestDisputePathViews(t *testing.T) {
	if got := disputePath("g1", false, "d1"); got != "/token-market/grants/g1/disputes/d1" {
		t.Fatalf("buyer path: %s", got)
	}
	if got := disputePath("g1", true, "d1"); got != "/token-market/provider/grants/g1/disputes/d1" {
		t.Fatalf("provider path: %s", got)
	}
}

// Pack downloads default to json and only switch the query value
// (and thus the saved extension) for csv.
func TestEvidencePackDownloadPathFormat(t *testing.T) {
	if got := evidencePackDownloadPath("g1", false, "p1", ""); got != "/token-market/grants/g1/evidence-packs/p1/download?format=json" {
		t.Fatalf("default format path: %s", got)
	}
	if got := evidencePackDownloadPath("g1", true, "p1", "csv"); got != "/token-market/provider/grants/g1/evidence-packs/p1/download?format=csv" {
		t.Fatalf("csv path: %s", got)
	}
	if got := evidencePackDownloadPath("g1", false, "p1", "xml"); got != "/token-market/grants/g1/evidence-packs/p1/download?format=json" {
		t.Fatalf("unknown format must fall back to json: %s", got)
	}
}

// List payloads: bare arrays become items, objects pass through,
// absent data yields an empty list (the sections render empty states
// instead of failing while the platform endpoints are not live yet).
func TestNormalizeListPayload(t *testing.T) {
	out := normalizeListPayload(json.RawMessage(`[{"id":"d1"},{"id":"d2"}]`))
	items, ok := out["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("array payload: %v", out)
	}
	obj := normalizeListPayload(json.RawMessage(`{"items":[{"id":"d1"}],"total":1}`))
	if obj["total"] != float64(1) {
		t.Fatalf("object payload must pass through: %v", obj)
	}
	for _, raw := range []json.RawMessage{nil, json.RawMessage(`null`), json.RawMessage(`"x"`)} {
		out := normalizeListPayload(raw)
		items, ok := out["items"].([]any)
		if !ok || len(items) != 0 {
			t.Fatalf("payload %q must yield an empty list: %v", string(raw), out)
		}
	}
}
