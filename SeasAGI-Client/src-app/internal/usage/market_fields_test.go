package usage

import "testing"

// P0 reconciliation: grant attribution recorded with a usage record
// must land on the stored record, and the seller's attestation must
// attach to (and persist with) the record it belongs to.
func TestRecordUsageV2MarketAttribution(t *testing.T) {
	svc := newTestService(t)
	svc.RecordUsageV2(UsageDetail{
		ChannelID:      "grant_grt_1",
		Model:          "gpt-4o",
		InputTokens:    10,
		OutputTokens:   5,
		GrantID:        "grt_1",
		RelayRequestID: "grt_1:abc123",
	})
	records := svc.GetAllRecords()
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	if records[0].GrantID != "grt_1" || records[0].RelayRequestID != "grt_1:abc123" {
		t.Fatalf("attribution not stored: %+v", records[0])
	}
}

func TestAttachAttestation(t *testing.T) {
	svc := newTestService(t)
	svc.RecordUsageV2(UsageDetail{
		ChannelID:      "grant_grt_1",
		Model:          "gpt-4o",
		InputTokens:    42,
		OutputTokens:   24,
		GrantID:        "grt_1",
		RelayRequestID: "grt_1:abc123",
	})

	if svc.AttachAttestation("grt_1:unknown", "payload.sig") {
		t.Fatal("attach to an unknown relay request id must fail")
	}
	if svc.AttachAttestation("", "payload.sig") {
		t.Fatal("attach with an empty relay request id must fail")
	}
	if !svc.AttachAttestation("grt_1:abc123", "payload.sig") {
		t.Fatal("attach must succeed for the recorded relay request id")
	}
	if got := svc.GetAllRecords()[0].Attestation; got != "payload.sig" {
		t.Fatalf("attestation = %q, want payload.sig", got)
	}
	// A second attestation must not overwrite the first.
	if svc.AttachAttestation("grt_1:abc123", "other.sig") {
		t.Fatal("already-attested record must not accept a second attestation")
	}

	// Persistence: a fresh service over the same file sees it.
	svc2 := &Service{path: svc.path}
	svc2.load()
	records := svc2.GetAllRecords()
	if len(records) != 1 || records[0].Attestation != "payload.sig" {
		t.Fatalf("attestation lost after reload: %+v", records)
	}
}
