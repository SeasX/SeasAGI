// Package entitlement fetches, verifies, and caches the client capability entitlement issued by the enterprise side.
//
// Design boundaries:
//   - Offline first: when not logged in or when fetching fails, use the local default capabilities, so core client features remain available without network.
//   - Minimal trust: only tokens that pass Ed25519 verification are written to the cache; plaintext capabilities are used only within the current session and not persisted.
//   - Entitlement is incremental: extra capabilities delivered by the server are layered on top of the local defaults and never remove open-source features.
package entitlement

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// TokenPrefix must stay consistent with the server's licensegate.ClientTokenPrefix.
	TokenPrefix = "seas-cli-v1."
	// PublicKeyEnv allows overriding the embedded public key in production/self-hosted deployments.
	PublicKeyEnv = "SEASAGI_CLIENT_LICENSE_PUBLIC_KEY"
	cacheVersion = 1
)

// EmbeddedPublicKey is injected via build flags (-ldflags -X); the public key is public and contains no private key.
var EmbeddedPublicKey string

var (
	ErrNoFetcher        = errors.New("entitlement: fetcher is not configured")
	ErrNotLoggedIn      = errors.New("entitlement: not logged in")
	ErrExpired          = errors.New("entitlement: license has expired")
	ErrNotVerified      = errors.New("entitlement: license verification is not configured")
	ErrInvalidSignature = errors.New("entitlement: license signature is invalid")
)

// localCapabilities are the open-source client's local default capabilities: usable without enterprise entitlement.
// Enterprise entitlement only adds on top of these, avoiding "unusable as soon as not logged in".
var localCapabilities = []string{"chat", "combo", "playground", "mitm", "market_browse"}

// Claims are the client entitlement claims issued by the server.
type Claims struct {
	Version      int      `json:"v"`
	LicenseID    string   `json:"lid"`
	Subject      string   `json:"sub"`
	TenantID     string   `json:"tid,omitempty"`
	PlanID       string   `json:"plan"`
	Capabilities []string `json:"caps"`
	ExpiresAt    string   `json:"exp"`
	IssuedAt     int64    `json:"iat"`
}

// Snapshot is the currently effective entitlement view on the client.
type Snapshot struct {
	UserID       string   `json:"user_id,omitempty"`
	TenantID     string   `json:"tenant_id,omitempty"`
	PlanID       string   `json:"plan_id"`
	Capabilities []string `json:"capabilities"`
	Models       []string `json:"models"`
	ExpiresAt    string   `json:"expires_at"`
	Signed       bool     `json:"signed"`
	Verified     bool     `json:"verified"`
	Source       string   `json:"source"`
	UpdatedAt    string   `json:"updated_at"`
}

// Has reports whether the current entitlement includes a capability.
func (s Snapshot) Has(capability string) bool {
	for _, c := range s.Capabilities {
		if c == capability {
			return true
		}
	}
	return false
}

type remoteResponse struct {
	UserID       string   `json:"user_id"`
	TenantID     string   `json:"tenant_id"`
	PlanID       string   `json:"plan_id"`
	Capabilities []string `json:"capabilities"`
	Models       []string `json:"models"`
	ExpiresAt    string   `json:"expires_at"`
	Signed       bool     `json:"signed"`
	LicenseKey   string   `json:"license_key"`
}

type cacheEnvelope struct {
	Version    int      `json:"version"`
	LicenseKey string   `json:"license_key"`
	Snapshot   Snapshot `json:"snapshot"`
}

// Service maintains the entitlement snapshot; it is concurrency-safe and readable from any goroutine.
type Service struct {
	mu        sync.RWMutex
	snap      Snapshot
	cachePath string
	pubkey    ed25519.PublicKey
	fetch     func(context.Context) ([]byte, error)
}

// NewService creates the entitlement service; an empty cachePath means no persistence.
func NewService(cachePath string) *Service {
	return &Service{
		snap:      LocalSnapshot(),
		cachePath: cachePath,
		pubkey:    loadPublicKey(),
	}
}

// LocalSnapshot returns the local default snapshot without any enterprise entitlement.
func LocalSnapshot() Snapshot {
	return Snapshot{
		PlanID:       "free",
		Capabilities: append([]string(nil), localCapabilities...),
		Source:       "local",
	}
}

// SetFetcher injects the platform request function, which returns the /license/entitlement response body.
func (s *Service) SetFetcher(f func(context.Context) ([]byte, error)) {
	s.mu.Lock()
	s.fetch = f
	s.mu.Unlock()
}

// SetPublicKey overrides the verification public key (used by tests or self-hosted deployments).
func (s *Service) SetPublicKey(pub ed25519.PublicKey) {
	s.mu.Lock()
	s.pubkey = pub
	s.mu.Unlock()
}

// Snapshot returns a copy of the current snapshot.
func (s *Service) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := s.snap
	out.Capabilities = append([]string(nil), s.snap.Capabilities...)
	out.Models = append([]string(nil), s.snap.Models...)
	return out
}

// Has reports whether the current entitlement includes a capability.
func (s *Service) Has(capability string) bool {
	return s.Snapshot().Has(capability)
}

// Refresh fetches and applies the latest entitlement; keeps the current snapshot on failure.
func (s *Service) Refresh(ctx context.Context) (Snapshot, error) {
	s.mu.RLock()
	fetch := s.fetch
	s.mu.RUnlock()
	if fetch == nil {
		return s.Snapshot(), ErrNoFetcher
	}
	body, err := fetch(ctx)
	if err != nil {
		return s.Snapshot(), err
	}
	return s.applyRemote(body)
}

func (s *Service) applyRemote(body []byte) (Snapshot, error) {
	var remote remoteResponse
	if err := json.Unmarshal(body, &remote); err != nil {
		return s.Snapshot(), fmt.Errorf("entitlement: decode response: %w", err)
	}

	snap := Snapshot{
		UserID:       remote.UserID,
		TenantID:     remote.TenantID,
		PlanID:       remote.PlanID,
		Capabilities: unionCapabilities(remote.Capabilities),
		Models:       append([]string(nil), remote.Models...),
		ExpiresAt:    remote.ExpiresAt,
		Signed:       remote.Signed,
		Source:       "remote",
		UpdatedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if snap.PlanID == "" {
		snap.PlanID = "free"
	}

	if !remote.Signed || remote.LicenseKey == "" {
		// Plaintext entitlement is effective only for the current session and is not written to the cache.
		snap.Verified = false
		s.set(snap)
		return s.Snapshot(), nil
	}

	claims, err := s.verify(remote.LicenseKey)
	if errors.Is(err, ErrNotVerified) {
		// Without a configured public key verification is impossible: still allow the current session to use plaintext capabilities, but do not persist.
		snap.Verified = false
		snap.Source = "remote-unverified"
		s.set(snap)
		return s.Snapshot(), nil
	}
	if err != nil {
		s.set(LocalSnapshot())
		return s.Snapshot(), ErrInvalidSignature
	}
	if expiredAt(claims.ExpiresAt) {
		s.set(LocalSnapshot())
		return s.Snapshot(), ErrExpired
	}

	snap.UserID = claims.Subject
	snap.TenantID = claims.TenantID
	snap.PlanID = claims.PlanID
	snap.Capabilities = unionCapabilities(claims.Capabilities)
	snap.ExpiresAt = claims.ExpiresAt
	snap.Verified = true
	snap.Source = "remote-signed"
	s.set(snap)
	s.writeCache(remote.LicenseKey, snap)
	return s.Snapshot(), nil
}

// LoadCache restores the signature-verified entitlement from disk; returns true on success.
func (s *Service) LoadCache() bool {
	s.mu.RLock()
	cachePath := s.cachePath
	s.mu.RUnlock()
	if cachePath == "" {
		return false
	}
	raw, err := os.ReadFile(cachePath)
	if err != nil {
		return false
	}
	var env cacheEnvelope
	if err := json.Unmarshal(raw, &env); err != nil || env.LicenseKey == "" {
		return false
	}
	claims, err := s.verify(env.LicenseKey)
	if err != nil {
		return false
	}
	if expiredAt(claims.ExpiresAt) {
		_ = os.Remove(cachePath)
		return false
	}
	snap := Snapshot{
		UserID:       claims.Subject,
		TenantID:     claims.TenantID,
		PlanID:       claims.PlanID,
		Capabilities: unionCapabilities(claims.Capabilities),
		Models:       append([]string(nil), env.Snapshot.Models...),
		ExpiresAt:    claims.ExpiresAt,
		Signed:       true,
		Verified:     true,
		Source:       "cache",
		UpdatedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	s.set(snap)
	return true
}

// Reset clears to the local default state, excluding enterprise entitlement.
func (s *Service) Reset() {
	s.set(LocalSnapshot())
}

func (s *Service) set(snap Snapshot) {
	s.mu.Lock()
	s.snap = snap
	s.mu.Unlock()
}

func (s *Service) verify(token string) (*Claims, error) {
	s.mu.RLock()
	pub := s.pubkey
	s.mu.RUnlock()
	if pub == nil {
		return nil, ErrNotVerified
	}
	trimmed := strings.TrimSpace(token)
	if !strings.HasPrefix(trimmed, TokenPrefix) {
		return nil, errors.New("entitlement: not a client license token")
	}
	parts := strings.Split(strings.TrimPrefix(trimmed, TokenPrefix), ".")
	if len(parts) != 2 {
		return nil, errors.New("entitlement: malformed client license")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("entitlement: invalid payload encoding")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("entitlement: invalid signature encoding")
	}
	if !ed25519.Verify(pub, payload, sig) {
		return nil, errors.New("entitlement: signature check failed")
	}
	var claims Claims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, errors.New("entitlement: invalid payload")
	}
	if claims.Version != 1 {
		return nil, fmt.Errorf("entitlement: unsupported license version %d", claims.Version)
	}
	if strings.TrimSpace(claims.Subject) == "" {
		return nil, errors.New("entitlement: license subject is empty")
	}
	return &claims, nil
}

func (s *Service) writeCache(token string, snap Snapshot) {
	s.mu.RLock()
	cachePath := s.cachePath
	s.mu.RUnlock()
	if cachePath == "" {
		return
	}
	raw, err := json.Marshal(cacheEnvelope{Version: cacheVersion, LicenseKey: token, Snapshot: snap})
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o700); err != nil {
		return
	}
	tmp := cachePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, cachePath)
}

func unionCapabilities(extra []string) []string {
	seen := make(map[string]bool, len(localCapabilities)+len(extra))
	out := make([]string, 0, len(localCapabilities)+len(extra))
	for _, list := range [][]string{localCapabilities, extra} {
		for _, c := range list {
			c = strings.TrimSpace(c)
			if c == "" || seen[c] {
				continue
			}
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

func expiredAt(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return time.Now().UTC().After(t)
		}
	}
	return true
}

func loadPublicKey() ed25519.PublicKey {
	for _, raw := range []string{os.Getenv(PublicKeyEnv), EmbeddedPublicKey} {
		if key, err := parsePublicKey(raw); err == nil {
			return key
		}
	}
	return nil
}

func parsePublicKey(raw string) (ed25519.PublicKey, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("empty public key")
	}
	if block, _ := pem.Decode([]byte(trimmed)); block != nil {
		if len(block.Bytes) == ed25519.PublicKeySize {
			return ed25519.PublicKey(block.Bytes), nil
		}
		if parsed, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
			if pub, ok := parsed.(ed25519.PublicKey); ok {
				return pub, nil
			}
		}
	}
	if data, err := hex.DecodeString(trimmed); err == nil && len(data) == ed25519.PublicKeySize {
		return ed25519.PublicKey(data), nil
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if data, err := enc.DecodeString(trimmed); err == nil && len(data) == ed25519.PublicKeySize {
			return ed25519.PublicKey(data), nil
		}
	}
	return nil, errors.New("invalid public key")
}
