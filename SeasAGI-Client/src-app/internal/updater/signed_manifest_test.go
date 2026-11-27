package updater

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func newTestSigningKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	return pub, priv
}

func testManifest() ReleaseManifest {
	sum := sha256.Sum256([]byte("installer-bytes"))
	return ReleaseManifest{
		Version: "1.4.0",
		Artifacts: []Artifact{
			{Name: "SeasAGI-macos.dmg", SHA256: hex.EncodeToString(sum[:]), Size: int64(len("installer-bytes"))},
		},
		SignedAt: time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC),
		KeyID:    "release-2026",
	}
}

func signTestManifest(t *testing.T, priv ed25519.PrivateKey, m ReleaseManifest) (payload, sig []byte) {
	t.Helper()
	payload, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	return payload, ed25519.Sign(priv, payload)
}

func TestVerifyManifestValid(t *testing.T) {
	pub, priv := newTestSigningKey(t)
	want := testManifest()
	payload, sig := signTestManifest(t, priv, want)

	got, err := VerifyManifest(payload, sig, pub)
	if err != nil {
		t.Fatalf("valid manifest should verify: %v", err)
	}
	if got.Version != want.Version || got.KeyID != want.KeyID {
		t.Fatalf("manifest = %+v, want %+v", got, want)
	}
	if !got.SignedAt.Equal(want.SignedAt) {
		t.Fatalf("signed_at = %v, want %v", got.SignedAt, want.SignedAt)
	}
	if len(got.Artifacts) != 1 || got.Artifacts[0] != want.Artifacts[0] {
		t.Fatalf("artifacts = %+v, want %+v", got.Artifacts, want.Artifacts)
	}
}

func TestVerifyManifestTamperedPayload(t *testing.T) {
	pub, priv := newTestSigningKey(t)
	payload, sig := signTestManifest(t, priv, testManifest())

	tampered := []byte(strings.Replace(string(payload), `"1.4.0"`, `"1.5.0"`, 1))
	if string(tampered) == string(payload) {
		t.Fatal("test payload was not modified")
	}
	if _, err := VerifyManifest(tampered, sig, pub); !errors.Is(err, ErrManifestSignature) {
		t.Fatalf("tampered payload should fail with ErrManifestSignature, got %v", err)
	}
}

func TestVerifyManifestTamperedSignature(t *testing.T) {
	pub, priv := newTestSigningKey(t)
	payload, sig := signTestManifest(t, priv, testManifest())

	bad := append([]byte(nil), sig...)
	bad[0] ^= 0xff
	if _, err := VerifyManifest(payload, bad, pub); !errors.Is(err, ErrManifestSignature) {
		t.Fatalf("tampered signature should fail with ErrManifestSignature, got %v", err)
	}
}

func TestVerifyManifestRejectsBadSignatureLength(t *testing.T) {
	pub, priv := newTestSigningKey(t)
	payload, sig := signTestManifest(t, priv, testManifest())

	if _, err := VerifyManifest(payload, sig[:len(sig)-1], pub); err == nil {
		t.Fatal("short signature must be rejected")
	}
	if _, err := VerifyManifest(payload, nil, pub); err == nil {
		t.Fatal("empty signature must be rejected")
	}
	shortPub := pub[:len(pub)-1]
	if _, err := VerifyManifest(payload, sig, shortPub); err == nil {
		t.Fatal("invalid public key length must be rejected")
	}
}

func TestVerifyManifestUnknownKeyID(t *testing.T) {
	pub, priv := newTestSigningKey(t)
	m := testManifest()
	m.KeyID = ""
	payload, sig := signTestManifest(t, priv, m)

	if _, err := VerifyManifest(payload, sig, pub); !errors.Is(err, ErrManifestKeyID) {
		t.Fatalf("empty KeyID should fail with ErrManifestKeyID, got %v", err)
	}

	// Key ring does not know release-2026.
	otherPub, _ := newTestSigningKey(t)
	ring := NewKeyRing()
	if err := ring.AddKey("release-2025", otherPub); err != nil {
		t.Fatalf("add key: %v", err)
	}
	payload, sig = signTestManifest(t, priv, testManifest())
	if _, err := VerifyManifestWithKeyRing(payload, sig, ring); !errors.Is(err, ErrUnknownSigningKey) {
		t.Fatalf("unknown KeyID should fail with ErrUnknownSigningKey, got %v", err)
	}
	if _, err := VerifyManifestWithKeyRing(payload, sig, nil); !errors.Is(err, ErrUnknownSigningKey) {
		t.Fatalf("nil key ring should fail with ErrUnknownSigningKey, got %v", err)
	}
}

func TestVerifyManifestWithKeyRingRotationAndRevocation(t *testing.T) {
	oldPub, _ := newTestSigningKey(t)
	pub, priv := newTestSigningKey(t)

	ring := NewKeyRing()
	if err := ring.AddKey("release-2025", oldPub); err != nil {
		t.Fatalf("add old key: %v", err)
	}
	if err := ring.AddKey("release-2026", pub); err != nil {
		t.Fatalf("add new key: %v", err)
	}

	payload, sig := signTestManifest(t, priv, testManifest())
	man, err := VerifyManifestWithKeyRing(payload, sig, ring)
	if err != nil {
		t.Fatalf("rotated key should verify: %v", err)
	}
	if man.KeyID != "release-2026" {
		t.Fatalf("KeyID = %q", man.KeyID)
	}

	if err := ring.Revoke("release-2026"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, ok := ring.Get("release-2026"); ok {
		t.Fatal("revoked key must not be returned")
	}
	if _, err := VerifyManifestWithKeyRing(payload, sig, ring); !errors.Is(err, ErrUnknownSigningKey) {
		t.Fatalf("revoked KeyID must fail verification, got %v", err)
	}
	if err := ring.AddKey("release-2026", pub); err == nil {
		t.Fatal("revoked KeyID must not be re-added")
	}
	if err := ring.Revoke("release-2026"); err == nil {
		t.Fatal("revoking an already revoked key should report an error")
	}
}

func TestVerifyManifestRejectsMalformedArtifacts(t *testing.T) {
	pub, priv := newTestSigningKey(t)

	badSHA := testManifest()
	badSHA.Artifacts[0].SHA256 = "not-a-sha256"
	payload, sig := signTestManifest(t, priv, badSHA)
	if _, err := VerifyManifest(payload, sig, pub); err == nil {
		t.Fatal("invalid artifact SHA-256 must be rejected")
	}

	negativeSize := testManifest()
	negativeSize.Artifacts[0].Size = -1
	payload, sig = signTestManifest(t, priv, negativeSize)
	if _, err := VerifyManifest(payload, sig, pub); err == nil {
		t.Fatal("negative artifact size must be rejected")
	}

	noArtifacts := testManifest()
	noArtifacts.Artifacts = nil
	payload, sig = signTestManifest(t, priv, noArtifacts)
	if _, err := VerifyManifest(payload, sig, pub); err == nil {
		t.Fatal("manifest without artifacts must be rejected")
	}
}

func TestEnsureNotDowngrade(t *testing.T) {
	cases := []struct {
		name        string
		current     string
		target      string
		wantErr     bool
		wantDowngrd bool
	}{
		{"same", "1.4.0", "1.4.0", false, false},
		{"upgrade", "1.4.0", "1.5.0", false, false},
		{"downgrade", "1.4.0", "1.3.9", true, true},
		{"downgrade-v-prefix", "v1.4.0", "v1.3.0", true, true},
		{"no-current", "", "1.0.0", false, false},
		{"no-target", "1.4.0", "", true, false},
	}
	for _, c := range cases {
		err := EnsureNotDowngrade(c.current, c.target)
		if c.wantErr {
			if err == nil {
				t.Errorf("%s: expected an error", c.name)
				continue
			}
			if c.wantDowngrd && !errors.Is(err, ErrDowngrade) {
				t.Errorf("%s: expected ErrDowngrade, got %v", c.name, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected error: %v", c.name, err)
		}
	}

	if err := EnsureNotDowngradeWithOverride("1.4.0", "1.3.0", true); err != nil {
		t.Fatalf("explicit allowDowngrade should permit rollback: %v", err)
	}
	if err := EnsureNotDowngradeWithOverride("1.4.0", "1.3.0", false); !errors.Is(err, ErrDowngrade) {
		t.Fatalf("allowDowngrade=false should reject rollback, got %v", err)
	}
}

func TestWebBindAllowed(t *testing.T) {
	cases := []struct {
		host string
		want bool
	}{
		{"127.0.0.1", true},
		{"localhost", true},
		{"LOCALHOST", true},
		{"::1", true},
		{"[::1]", true},
		{"", false},
		{"0.0.0.0", false},
		{"::", false},
		{"10.0.0.5", false},
		{"192.168.1.1", false},
		{"example.com", false},
	}
	for _, c := range cases {
		if got := WebBindAllowed(c.host); got != c.want {
			t.Errorf("WebBindAllowed(%q) = %v, want %v", c.host, got, c.want)
		}
	}
}
