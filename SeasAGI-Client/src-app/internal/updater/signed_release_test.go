package updater

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/buildinfo"
)

// withSignedReleaseEnv configures the release-signing env and injects an
// in-memory manifest fetcher so verification can be exercised without network.
func withSignedReleaseEnv(t *testing.T, pub ed25519.PublicKey, payload, sig []byte) {
	t.Helper()
	t.Setenv(updatePubKeyEnv, hex.EncodeToString(pub))
	t.Setenv(updateManifestURLEnv, "https://github.com/SeasX/seasagi/releases/download/v1.4.0/manifest.json")
	t.Setenv(updateManifestSigURLEnv, "https://github.com/SeasX/seasagi/releases/download/v1.4.0/manifest.json.sig")
	t.Setenv(updateAllowDowngradeEnv, "")

	prev := fetchSignedRelease
	fetchSignedRelease = func(manifestURL, sigURL string) ([]byte, []byte, error) {
		return payload, []byte(hex.EncodeToString(sig)), nil
	}
	t.Cleanup(func() { fetchSignedRelease = prev })
}

func TestVerifySignedReleaseDisabledWithoutKey(t *testing.T) {
	t.Setenv(updatePubKeyEnv, "")
	status := &UpdateStatus{AssetName: "SeasAGI-macos.dmg"}
	got, err := verifySignedRelease(status, "abc")
	if err != nil {
		t.Fatalf("without a configured key the legacy flow must be unchanged: %v", err)
	}
	if got != "abc" {
		t.Fatalf("expected SHA passthrough %q, got %q", "abc", got)
	}
}

func TestVerifySignedReleaseRejectsBadSignature(t *testing.T) {
	pub, _ := newTestSigningKey(t)       // trusted key
	_, wrongPriv := newTestSigningKey(t) // unrelated signer
	payload, sig := signTestManifest(t, wrongPriv, testManifest())
	withSignedReleaseEnv(t, pub, payload, sig)

	status := &UpdateStatus{AssetName: "SeasAGI-macos.dmg"}
	if _, err := verifySignedRelease(status, ""); !errors.Is(err, ErrManifestSignature) {
		t.Fatalf("invalid signature must abort the update, got %v", err)
	}
}

func TestVerifySignedReleaseRejectsTamperedArtifactDigest(t *testing.T) {
	pub, priv := newTestSigningKey(t)
	payload, sig := signTestManifest(t, priv, testManifest())
	withSignedReleaseEnv(t, pub, payload, sig)

	status := &UpdateStatus{AssetName: "SeasAGI-macos.dmg"}
	if _, err := verifySignedRelease(status, strings.Repeat("0", 64)); err == nil {
		t.Fatal("digest that disagrees with the signed manifest must be rejected")
	}
}

func TestVerifySignedReleaseAcceptsValidManifest(t *testing.T) {
	pub, priv := newTestSigningKey(t)
	m := testManifest()
	m.Version = "999.0.0" // guaranteed upgrade regardless of the build version
	payload, sig := signTestManifest(t, priv, m)
	withSignedReleaseEnv(t, pub, payload, sig)

	status := &UpdateStatus{AssetName: m.Artifacts[0].Name}
	got, err := verifySignedRelease(status, m.Artifacts[0].SHA256)
	if err != nil {
		t.Fatalf("valid signed manifest should pass: %v", err)
	}
	if got != m.Artifacts[0].SHA256 {
		t.Fatalf("resolved SHA = %q, want %q", got, m.Artifacts[0].SHA256)
	}
}

func TestVerifySignedReleaseRejectsMissingArtifact(t *testing.T) {
	pub, priv := newTestSigningKey(t)
	payload, sig := signTestManifest(t, priv, testManifest())
	withSignedReleaseEnv(t, pub, payload, sig)

	status := &UpdateStatus{AssetName: "other.dmg"}
	if _, err := verifySignedRelease(status, ""); err == nil {
		t.Fatal("artifact absent from the signed manifest must be rejected")
	}
}

func TestVerifySignedReleaseRejectsDowngrade(t *testing.T) {
	pub, priv := newTestSigningKey(t)
	m := testManifest()
	m.Version = "0.0.1"
	payload, sig := signTestManifest(t, priv, m)
	withSignedReleaseEnv(t, pub, payload, sig)

	prev := buildinfo.Version
	buildinfo.Version = "1.0.0"
	t.Cleanup(func() { buildinfo.Version = prev })

	status := &UpdateStatus{AssetName: m.Artifacts[0].Name}
	if _, err := verifySignedRelease(status, ""); !errors.Is(err, ErrDowngrade) {
		t.Fatalf("downgrade must be rejected, got %v", err)
	}

	t.Setenv(updateAllowDowngradeEnv, "1")
	if _, err := verifySignedRelease(status, ""); err != nil {
		t.Fatalf("explicit downgrade override should allow the rollback: %v", err)
	}
}
