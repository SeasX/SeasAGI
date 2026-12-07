package entitlement

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testKeyPair(t *testing.T) (ed25519.PrivateKey, ed25519.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return priv, pub
}

func signTestToken(t *testing.T, priv ed25519.PrivateKey, claims Claims) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	sig := ed25519.Sign(priv, payload)
	return TokenPrefix + base64.RawURLEncoding.EncodeToString(payload) + "." +
		base64.RawURLEncoding.EncodeToString(sig)
}

func remoteBody(t *testing.T, resp remoteResponse) []byte {
	t.Helper()
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal remote: %v", err)
	}
	return raw
}

func TestRefreshVerifiesSignedLicense(t *testing.T) {
	priv, pub := testKeyPair(t)
	token := signTestToken(t, priv, Claims{
		Version:      1,
		LicenseID:    "cli_1",
		Subject:      "u1",
		TenantID:     "t1",
		PlanID:       "pro",
		Capabilities: []string{"chat", "semantic_routing"},
		ExpiresAt:    time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
	})
	cachePath := filepath.Join(t.TempDir(), "entitlement.json")
	svc := NewService(cachePath)
	svc.SetPublicKey(pub)
	svc.SetFetcher(func(context.Context) ([]byte, error) {
		return remoteBody(t, remoteResponse{
			UserID: "u1", TenantID: "t1", PlanID: "pro",
			Capabilities: []string{"chat", "semantic_routing"},
			ExpiresAt:    time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
			Signed:       true, LicenseKey: token,
		}), nil
	})

	snap, err := svc.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if !snap.Verified || !snap.Signed || snap.PlanID != "pro" {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	if !snap.Has("semantic_routing") || !snap.Has("combo") {
		t.Fatalf("capabilities must include granted + local: %v", snap.Capabilities)
	}
	if _, err := os.Stat(cachePath); err != nil {
		t.Fatalf("verified license must be cached: %v", err)
	}
}

// tamperSignature flips the first character of the signature, ensuring the tampered token differs from the original.
func tamperSignature(token string) string {
	parts := strings.SplitN(strings.TrimPrefix(token, TokenPrefix), ".", 2)
	if len(parts) != 2 || parts[1] == "" {
		return token + "A"
	}
	replacement := byte('A')
	if parts[1][0] == 'A' {
		replacement = 'B'
	}
	return TokenPrefix + parts[0] + "." + string(replacement) + parts[1][1:]
}

func TestRefreshRejectsTamperedSignature(t *testing.T) {
	priv, pub := testKeyPair(t)
	token := signTestToken(t, priv, Claims{
		Version: 1, Subject: "u1", PlanID: "pro",
		Capabilities: []string{"chat", "semantic_routing"},
		ExpiresAt:    time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
	})
	// Flip the first character of the signature so it differs from the original and remains a valid base64 character, avoiding occasional failures when a random tail happens to be identical.
	tampered := tamperSignature(token)

	svc := NewService("")
	svc.SetPublicKey(pub)
	svc.SetFetcher(func(context.Context) ([]byte, error) {
		return remoteBody(t, remoteResponse{
			PlanID: "pro", Capabilities: []string{"chat", "semantic_routing"},
			Signed: true, LicenseKey: tampered,
		}), nil
	})

	snap, err := svc.Refresh(context.Background())
	if !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature, got %v", err)
	}
	if snap.Has("semantic_routing") {
		t.Fatalf("tampered capabilities must not be trusted: %v", snap.Capabilities)
	}
}

func TestRefreshUnsignedNotCached(t *testing.T) {
	cachePath := filepath.Join(t.TempDir(), "entitlement.json")
	svc := NewService(cachePath)
	svc.SetPublicKey(nil)
	svc.SetFetcher(func(context.Context) ([]byte, error) {
		return remoteBody(t, remoteResponse{
			PlanID: "free", Capabilities: []string{"chat", "semantic_routing"},
			Signed: false,
		}), nil
	})

	snap, err := svc.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if snap.Verified {
		t.Fatalf("unsigned license must not be marked verified")
	}
	if !snap.Has("semantic_routing") {
		t.Fatalf("unsigned capabilities should work for the current session")
	}
	if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
		t.Fatalf("unsigned license must not be cached")
	}
}

func TestExpiredLicenseFallsBackToLocal(t *testing.T) {
	priv, pub := testKeyPair(t)
	token := signTestToken(t, priv, Claims{
		Version: 1, Subject: "u1", PlanID: "pro",
		Capabilities: []string{"chat", "semantic_routing"},
		ExpiresAt:    time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
	})
	svc := NewService("")
	svc.SetPublicKey(pub)
	svc.SetFetcher(func(context.Context) ([]byte, error) {
		return remoteBody(t, remoteResponse{
			PlanID: "pro", Capabilities: []string{"chat", "semantic_routing"},
			Signed: true, LicenseKey: token,
		}), nil
	})

	snap, err := svc.Refresh(context.Background())
	if !errors.Is(err, ErrExpired) {
		t.Fatalf("expected ErrExpired, got %v", err)
	}
	if snap.Has("semantic_routing") {
		t.Fatalf("expired license must not grant premium capabilities")
	}
	if snap.PlanID != "free" {
		t.Fatalf("expired license must fall back to free, got %q", snap.PlanID)
	}
}

func TestRefreshWithoutPublicKeyKeepsSessionOnly(t *testing.T) {
	svc := NewService("")
	svc.SetPublicKey(nil)
	svc.SetFetcher(func(context.Context) ([]byte, error) {
		return remoteBody(t, remoteResponse{
			PlanID: "pro", Capabilities: []string{"chat", "semantic_routing"},
			Signed: true, LicenseKey: TokenPrefix + "abc.def",
		}), nil
	})

	snap, err := svc.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if snap.Verified || snap.Source != "remote-unverified" {
		t.Fatalf("unverifiable license must stay session-only: %+v", snap)
	}
}

func TestLoadCacheRestoresVerified(t *testing.T) {
	priv, pub := testKeyPair(t)
	exp := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	token := signTestToken(t, priv, Claims{
		Version: 1, Subject: "u1", TenantID: "t1", PlanID: "pro",
		Capabilities: []string{"chat", "price_evidence"}, ExpiresAt: exp,
	})
	cachePath := filepath.Join(t.TempDir(), "entitlement.json")
	svc := NewService(cachePath)
	svc.SetPublicKey(pub)
	svc.SetFetcher(func(context.Context) ([]byte, error) {
		return remoteBody(t, remoteResponse{
			UserID: "u1", PlanID: "pro",
			Capabilities: []string{"chat", "price_evidence"},
			ExpiresAt:    exp, Signed: true, LicenseKey: token,
		}), nil
	})
	if _, err := svc.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	restored := NewService(cachePath)
	restored.SetPublicKey(pub)
	if !restored.LoadCache() {
		t.Fatalf("expected cache to be restored")
	}
	snap := restored.Snapshot()
	if !snap.Verified || snap.Source != "cache" || !snap.Has("price_evidence") {
		t.Fatalf("unexpected restored snapshot: %+v", snap)
	}
}

func TestLocalSnapshotHasNoPremiumCapability(t *testing.T) {
	svc := NewService("")
	snap := svc.Snapshot()
	if !snap.Has("chat") || snap.Has("semantic_routing") {
		t.Fatalf("local snapshot must keep core but not premium capabilities: %v", snap.Capabilities)
	}
	if svc.Has("semantic_routing") {
		t.Fatalf("Has must reflect snapshot")
	}
}
