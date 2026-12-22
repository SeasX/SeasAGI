package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

// P0 reconciliation, buyer side: a grant call answered by the relay
// must land in the local log and usage stores with the grant id and
// the relay-minted request id, and the request body must be retained
// locally so the buyer can later show what was actually sent.
func TestBuyerGrantCallCapturesRelayRequestID(t *testing.T) {
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(nodeHeaderRequestID, "grt_client_e2e:deadbeef")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-relay","object":"chat.completion","model":"test-model","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":7}}`)
	}))
	defer relay.Close()
	upstream, _ := newRecordingUpstream(t, "/v1/chat/completions", "byok-should-not-be-used")

	svc := newIntegrationGateway(t, marketGrantConfig(t, upstream.URL, relay.URL, false))
	usageSvc := usage.NewService()
	svc.SetUsageService(usageSvc)

	rec := postChat(t, svc, `{"model":"test-model","messages":[{"role":"user","content":"buyer-marker"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	logsList, err := svc.logSvc.ListLogs(10, 0)
	if err != nil {
		t.Fatalf("ListLogs: %v", err)
	}
	var found bool
	for _, entry := range logsList {
		if entry.GrantID != "grt_client_e2e" {
			continue
		}
		found = true
		if entry.RelayRequestID != "grt_client_e2e:deadbeef" {
			t.Fatalf("log relay request id = %q, want grt_client_e2e:deadbeef", entry.RelayRequestID)
		}
		if !strings.Contains(entry.RequestBody, "buyer-marker") {
			t.Fatalf("log request body not retained: %q", entry.RequestBody)
		}
	}
	if !found {
		t.Fatalf("no log entry carries the grant id: %+v", logsList)
	}

	var usageFound bool
	for _, record := range usageSvc.GetAllRecords() {
		if record.GrantID == "grt_client_e2e" {
			usageFound = true
			if record.RelayRequestID != "grt_client_e2e:deadbeef" {
				t.Fatalf("usage relay request id = %q, want grt_client_e2e:deadbeef", record.RelayRequestID)
			}
		}
	}
	if !usageFound {
		t.Fatal("no usage record carries the grant id")
	}
}

// P0 reconciliation, buyer failure: a relay 5xx must still leave a
// local trail (grant + relay request id) and must count as an error
// in the buyer activity window.
func TestBuyerGrantFailureCapturesRelayRequestIDAndCountsError(t *testing.T) {
	_ = DrainMarketActivity()
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(nodeHeaderRequestID, "grt_client_e2e:fail1")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"relay unavailable","code":"upstream_down"}`)
	}))
	defer relay.Close()
	upstream, _ := newRecordingUpstream(t, "/v1/chat/completions", "byok-should-not-be-used")

	svc := newIntegrationGateway(t, marketGrantConfig(t, upstream.URL, relay.URL, false))
	rec := postChat(t, svc, `{"model":"test-model","messages":[{"role":"user","content":"will-fail"}]}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 fail-closed, body = %s", rec.Code, rec.Body.String())
	}

	logsList, err := svc.logSvc.ListLogs(10, 0)
	if err != nil {
		t.Fatalf("ListLogs: %v", err)
	}
	var found bool
	for _, entry := range logsList {
		if entry.GrantID == "grt_client_e2e" {
			found = true
			if entry.RelayRequestID != "grt_client_e2e:fail1" {
				t.Fatalf("log relay request id = %q, want grt_client_e2e:fail1", entry.RelayRequestID)
			}
			if entry.Status != "failure" {
				t.Fatalf("log status = %q, want failure", entry.Status)
			}
		}
	}
	if !found {
		t.Fatalf("no log entry carries the grant id: %+v", logsList)
	}

	var buyer *MarketActivityEntry
	entries := DrainMarketActivity()
	for i := range entries {
		if entries[i].Role == "buyer" && entries[i].GrantID == "grt_client_e2e" {
			buyer = &entries[i]
		}
	}
	if buyer == nil || buyer.Requests != 1 || buyer.Errors != 1 {
		t.Fatalf("buyer activity = %+v, want requests=1 errors=1", buyer)
	}
}

// P0 reconciliation, seller node path: the signed node headers carry
// the grant id and the relay request id; both must land on the node's
// own log and usage records.
func TestNodeProxyRecordsGrantAttribution(t *testing.T) {
	_ = DrainMarketActivity()
	upstream, _ := newRecordingUpstream(t, "/v1/chat/completions", "node-ok")
	svc := newIntegrationGateway(t, writeIntegrationConfig(t, upstream.URL, map[string]any{"rtk_enabled": false, "caveman_enabled": false}))
	usageSvc := usage.NewService()
	svc.SetUsageService(usageSvc)
	const secret = "node-secret"
	withNodeSecret(t, secret)

	body := []byte(`{"model":"test-model","messages":[{"role":"user","content":"hi-node"}]}`)
	req := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", strings.NewReader(string(body)))
	req.Header.Set("X-Grant-Id", "grt_node_1")
	req.Header.Set(nodeHeaderRequestID, "grt_node_1:req-7")
	req.Header.Set(nodeHeaderModel, "test-model")
	signNodeRequest(req, secret, body)

	rec := httptest.NewRecorder()
	svc.NodeProxy(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	logsList, err := svc.logSvc.ListLogs(10, 0)
	if err != nil {
		t.Fatalf("ListLogs: %v", err)
	}
	var found bool
	for _, entry := range logsList {
		if entry.GrantID == "grt_node_1" {
			found = true
			if entry.RelayRequestID != "grt_node_1:req-7" {
				t.Fatalf("log relay request id = %q, want grt_node_1:req-7", entry.RelayRequestID)
			}
		}
	}
	if !found {
		t.Fatalf("no log entry carries the grant id: %+v", logsList)
	}

	var usageFound bool
	for _, record := range usageSvc.GetAllRecords() {
		if record.GrantID == "grt_node_1" && record.RelayRequestID == "grt_node_1:req-7" {
			usageFound = true
		}
	}
	if !usageFound {
		t.Fatal("no usage record carries the grant attribution")
	}

	var seller *MarketActivityEntry
	entries := DrainMarketActivity()
	for i := range entries {
		if entries[i].Role == "seller" && entries[i].GrantID == "grt_node_1" {
			seller = &entries[i]
		}
	}
	if seller == nil || seller.Requests != 1 || seller.Errors != 0 {
		t.Fatalf("seller activity = %+v, want requests=1 errors=0", seller)
	}
}

// P0 reconciliation, sealed node path: the attestation the node
// produces for a sealed call must be persisted on the seller's own
// usage record, keyed by the relay request id, so the seller can
// later prove what it served.
func TestSealedNodeAttestationPersisted(t *testing.T) {
	const (
		attestGrantID  = "grt_attest"
		attestRelayReq = "relay-req-attest-1"
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"chatcmpl-x","object":"chat.completion","model":"test-model","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":42,"completion_tokens":24,"total_tokens":66}}`, e2eCompletionMarker)
	}))
	defer upstream.Close()

	svc := newIntegrationGateway(t, writeIntegrationConfig(t, upstream.URL, nil))
	usageSvc := usage.NewService()
	svc.SetUsageService(usageSvc)

	withNodeSecret(t, "node-secret")
	privB64, pubB64, err := GenerateNodeE2EKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	SetNodeE2EPrivateKey(privB64)
	t.Cleanup(func() { SetNodeE2EPrivateKey("") })

	svc.e2eInfoMu.Lock()
	if svc.e2eInfoCache == nil {
		svc.e2eInfoCache = map[string]*cachedE2EInfo{}
	}
	svc.e2eInfoCache[attestGrantID] = &cachedE2EInfo{
		info: &grantE2EInfo{Available: true, Required: false, PubKey: pubB64, NodeID: "nd_attest"},
		at:   time.Now(),
	}
	svc.e2eInfoMu.Unlock()

	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		nodeReq, _ := http.NewRequest(http.MethodPost, "http://node.local/node/v1/chat/completions", strings.NewReader(string(raw)))
		nodeReq.Header.Set("Content-Type", "application/json")
		nodeReq.Header.Set("X-Grant-Id", attestGrantID)
		nodeReq.Header.Set(nodeHeaderModel, "test-model")
		nodeReq.Header.Set(e2eHeader, "1")
		nodeReq.Header.Set(nodeHeaderRequestID, attestRelayReq)
		signNodeRequest(nodeReq, "node-secret", raw)
		rec := httptest.NewRecorder()
		svc.NodeProxy(rec, nodeReq)
		w.Header().Set("Content-Type", "application/x-seasagi-e2e")
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	defer relay.Close()

	plainBody := []byte(`{"model":"test-model","messages":[{"role":"user","content":"` + e2ePromptMarker + `"}]}`)
	resp, err := svc.forwardViaGrant(context.Background(), relay.URL, attestGrantID, protocol.FormatOpenAIChat, "", "/v1/chat/completions", plainBody)
	if err != nil {
		t.Fatalf("forwardViaGrant: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	var found *usage.UsageRecord
	records := usageSvc.GetAllRecords()
	for i := range records {
		if records[i].RelayRequestID == attestRelayReq {
			found = &records[i]
		}
	}
	if found == nil {
		t.Fatalf("no usage record for relay request %s: %+v", attestRelayReq, records)
	}
	if found.GrantID != attestGrantID {
		t.Fatalf("usage grant id = %q, want %s", found.GrantID, attestGrantID)
	}
	if found.Attestation == "" {
		t.Fatal("attestation was not persisted on the usage record")
	}
	// The persisted attestation must decode to this call's binding and
	// verify against the node secret (MAC rebuilt over its own fields).
	parts := strings.SplitN(found.Attestation, ".", 2)
	if len(parts) != 2 {
		t.Fatalf("attestation shape: %q", found.Attestation)
	}
	payloadRaw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("attestation payload decode: %v", err)
	}
	var att usageAttestation
	if err := json.Unmarshal(payloadRaw, &att); err != nil {
		t.Fatalf("attestation payload parse: %v", err)
	}
	if att.RequestID != attestRelayReq || att.GrantID != attestGrantID {
		t.Fatalf("attestation binding = %+v, want req=%s grant=%s", att, attestRelayReq, attestGrantID)
	}
	if att.InputTokens != 42 || att.OutputTokens != 24 {
		t.Fatalf("attestation usage = %d/%d, want 42/24", att.InputTokens, att.OutputTokens)
	}
	if rebuilt := buildUsageAttestation("node-secret", att); rebuilt != found.Attestation {
		t.Fatalf("persisted attestation MAC does not verify:\n got %s\nwant %s", found.Attestation, rebuilt)
	}
}
