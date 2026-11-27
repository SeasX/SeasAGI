package updater

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const maxSignedManifestSize = 4 << 20 // signed manifest payload max 4MB

var (
	// ErrManifestSignature reports a signature that does not match the payload.
	ErrManifestSignature = errors.New("updater: invalid manifest signature")
	// ErrManifestKeyID reports a missing or mismatched signing key id.
	ErrManifestKeyID = errors.New("updater: manifest has no valid key id")
	// ErrUnknownSigningKey reports a KeyID that is unknown or revoked.
	ErrUnknownSigningKey = errors.New("updater: unknown or revoked signing key")
	// ErrDowngrade reports a target version older than the installed one.
	ErrDowngrade = errors.New("updater: refusing version downgrade")
)

// Artifact describes one downloadable release artifact and its expected digest.
type Artifact struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// ReleaseManifest is the signed release metadata the updater trusts: the version
// to install, the artifacts it may fetch and the signing key that produced it.
type ReleaseManifest struct {
	Version   string     `json:"version"`
	Artifacts []Artifact `json:"artifacts"`
	SignedAt  time.Time  `json:"signed_at"`
	KeyID     string     `json:"key_id"`
}

// VerifyManifest verifies sig over payload with pubKey and returns the decoded,
// structurally validated manifest.
//
// A malformed signature length, an invalid signature, an empty KeyID or an
// artifact with a bad SHA-256/size are all rejected. Callers that select the key
// by KeyID (rotation/revocation) should use VerifyManifestWithKeyRing.
func VerifyManifest(payload, sig []byte, pubKey ed25519.PublicKey) (*ReleaseManifest, error) {
	if len(pubKey) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("updater: invalid public key length %d", len(pubKey))
	}
	manifest, err := verifyManifestSignature(payload, sig, pubKey)
	if err != nil {
		return nil, err
	}
	if err := validateManifest(manifest); err != nil {
		return nil, err
	}
	return manifest, nil
}

// VerifyManifestWithKeyRing selects the trusted key by the manifest KeyID and
// verifies the payload with it. Revoked or unknown KeyIDs fail verification.
func VerifyManifestWithKeyRing(payload, sig []byte, ring *KeyRing) (*ReleaseManifest, error) {
	if ring == nil {
		return nil, fmt.Errorf("%w: nil key ring", ErrUnknownSigningKey)
	}
	var header struct {
		KeyID string `json:"key_id"`
	}
	if err := json.Unmarshal(payload, &header); err != nil {
		return nil, fmt.Errorf("updater: decode manifest header: %w", err)
	}
	keyID := strings.TrimSpace(header.KeyID)
	if keyID == "" {
		return nil, ErrManifestKeyID
	}
	pubKey, ok := ring.Get(keyID)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownSigningKey, keyID)
	}
	manifest, err := VerifyManifest(payload, sig, pubKey)
	if err != nil {
		return nil, err
	}
	if manifest.KeyID != keyID {
		return nil, fmt.Errorf("%w: signer key id %q does not match payload %q", ErrManifestKeyID, manifest.KeyID, keyID)
	}
	return manifest, nil
}

func verifyManifestSignature(payload, sig []byte, pubKey ed25519.PublicKey) (*ReleaseManifest, error) {
	if len(sig) != ed25519.SignatureSize {
		return nil, fmt.Errorf("updater: invalid manifest signature length %d", len(sig))
	}
	if len(payload) == 0 || len(payload) > maxSignedManifestSize {
		return nil, fmt.Errorf("updater: manifest payload size %d out of range", len(payload))
	}
	if !ed25519.Verify(pubKey, payload, sig) {
		return nil, ErrManifestSignature
	}
	var manifest ReleaseManifest
	if err := json.Unmarshal(payload, &manifest); err != nil {
		return nil, fmt.Errorf("updater: decode manifest: %w", err)
	}
	return &manifest, nil
}

// validateManifest checks the fields the updater relies on before any artifact
// is downloaded.
func validateManifest(m *ReleaseManifest) error {
	m.Version = strings.TrimSpace(m.Version)
	if m.Version == "" {
		return fmt.Errorf("updater: manifest has no version")
	}
	m.KeyID = strings.TrimSpace(m.KeyID)
	if m.KeyID == "" {
		return ErrManifestKeyID
	}
	if len(m.Artifacts) == 0 {
		return fmt.Errorf("updater: manifest for %s has no artifacts", m.Version)
	}
	seen := make(map[string]bool, len(m.Artifacts))
	for i := range m.Artifacts {
		a := &m.Artifacts[i]
		a.Name = strings.TrimSpace(a.Name)
		if a.Name == "" {
			return fmt.Errorf("updater: artifact %d has no name", i)
		}
		if seen[a.Name] {
			return fmt.Errorf("updater: duplicate artifact %q", a.Name)
		}
		seen[a.Name] = true
		a.SHA256 = strings.ToLower(strings.TrimSpace(a.SHA256))
		if !isHexSHA256(a.SHA256) {
			return fmt.Errorf("updater: artifact %q has invalid SHA-256", a.Name)
		}
		if a.Size < 0 {
			return fmt.Errorf("updater: artifact %q has negative size", a.Name)
		}
	}
	return nil
}

// EnsureNotDowngrade rejects target versions older than current. Downgrades are
// blocked by default because a rollback can revive a known-vulnerable build.
func EnsureNotDowngrade(current, target string) error {
	return ensureNotDowngrade(current, target, false)
}

// EnsureNotDowngradeWithOverride is EnsureNotDowngrade with an explicit operator
// override: allowDowngrade=true permits a deliberate rollback.
func EnsureNotDowngradeWithOverride(current, target string, allowDowngrade bool) error {
	return ensureNotDowngrade(current, target, allowDowngrade)
}

func ensureNotDowngrade(current, target string, allowDowngrade bool) error {
	current = strings.TrimSpace(current)
	target = strings.TrimSpace(target)
	if target == "" {
		return fmt.Errorf("updater: no target version")
	}
	if current == "" {
		return nil
	}
	if !allowDowngrade && versionGreaterThan(current, target) {
		return fmt.Errorf("%w: current %s, target %s", ErrDowngrade, current, target)
	}
	return nil
}

// KeyRing holds the ed25519 release-signing public keys trusted by the client
// and supports key rotation (new KeyID) and revocation.
type KeyRing struct {
	mu      sync.RWMutex
	keys    map[string]ed25519.PublicKey
	revoked map[string]bool
}

// NewKeyRing creates an empty key ring.
func NewKeyRing() *KeyRing {
	return &KeyRing{
		keys:    make(map[string]ed25519.PublicKey),
		revoked: make(map[string]bool),
	}
}

// AddKey registers a trusted signing key. A revoked KeyID cannot be re-added;
// rotate to a new KeyID instead.
func (r *KeyRing) AddKey(keyID string, pubKey ed25519.PublicKey) error {
	keyID = strings.TrimSpace(keyID)
	if keyID == "" {
		return fmt.Errorf("updater: empty signing key id")
	}
	if len(pubKey) != ed25519.PublicKeySize {
		return fmt.Errorf("updater: invalid public key length %d", len(pubKey))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.revoked[keyID] {
		return fmt.Errorf("%w: %q", ErrUnknownSigningKey, keyID)
	}
	if r.keys == nil {
		r.keys = make(map[string]ed25519.PublicKey)
	}
	r.keys[keyID] = append(ed25519.PublicKey(nil), pubKey...)
	return nil
}

// Revoke removes a trusted key and permanently marks its KeyID as revoked.
func (r *KeyRing) Revoke(keyID string) error {
	keyID = strings.TrimSpace(keyID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.keys[keyID]; !ok {
		return fmt.Errorf("%w: %q", ErrUnknownSigningKey, keyID)
	}
	if r.revoked == nil {
		r.revoked = make(map[string]bool)
	}
	r.revoked[keyID] = true
	delete(r.keys, keyID)
	return nil
}

// Get returns the trusted key for keyID. Revoked keys are never returned.
func (r *KeyRing) Get(keyID string) (ed25519.PublicKey, bool) {
	keyID = strings.TrimSpace(keyID)
	r.mu.RLock()
	defer r.mu.RUnlock()
	key, ok := r.keys[keyID]
	if !ok {
		return nil, false
	}
	return append(ed25519.PublicKey(nil), key...), true
}
