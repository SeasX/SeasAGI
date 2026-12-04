// Package entitlement 负责获取、验签与缓存企业端签发的客户端能力授权。
//
// 设计边界：
//   - 离线优先：未登录或拉取失败时使用本地默认能力，客户端核心功能不因断网不可用。
//   - 最小信任：只有 Ed25519 验签通过的令牌才写缓存；明文能力仅当前会话内使用，不落盘。
//   - 授权是增量：服务端下发的额外能力叠加在本地默认能力之上，不会取走开源功能。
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
	// TokenPrefix 必须与服务端 licensegate.ClientTokenPrefix 保持一致。
	TokenPrefix = "seas-cli-v1."
	// PublicKeyEnv 允许在生产/自建部署中覆盖内嵌公钥。
	PublicKeyEnv = "SEASAGI_CLIENT_LICENSE_PUBLIC_KEY"
	cacheVersion = 1
)

// EmbeddedPublicKey 由构建参数注入（-ldflags -X），公钥可公开，不含私钥。
var EmbeddedPublicKey string

var (
	ErrNoFetcher        = errors.New("entitlement: fetcher is not configured")
	ErrNotLoggedIn      = errors.New("entitlement: not logged in")
	ErrExpired          = errors.New("entitlement: license has expired")
	ErrNotVerified      = errors.New("entitlement: license verification is not configured")
	ErrInvalidSignature = errors.New("entitlement: license signature is invalid")
)

// localCapabilities 是开源客户端的本地默认能力：不依赖企业授权即可使用。
// 企业授权只在此基础上追加，避免"未登录即降级成不可用"。
var localCapabilities = []string{"chat", "combo", "playground", "mitm", "market_browse"}

// Claims 是服务端签发的客户端授权声明。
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

// Snapshot 是客户端当前生效的授权视图。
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

// Has 判断当前授权是否包含某个能力。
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

// Service 维护授权快照；并发安全，可在任意 goroutine 读取。
type Service struct {
	mu        sync.RWMutex
	snap      Snapshot
	cachePath string
	pubkey    ed25519.PublicKey
	fetch     func(context.Context) ([]byte, error)
}

// NewService 创建授权服务；cachePath 为空表示不落盘。
func NewService(cachePath string) *Service {
	return &Service{
		snap:      LocalSnapshot(),
		cachePath: cachePath,
		pubkey:    loadPublicKey(),
	}
}

// LocalSnapshot 返回不含任何企业授权的本地默认快照。
func LocalSnapshot() Snapshot {
	return Snapshot{
		PlanID:       "free",
		Capabilities: append([]string(nil), localCapabilities...),
		Source:       "local",
	}
}

// SetFetcher 注入平台请求函数，返回 /license/entitlement 的响应体。
func (s *Service) SetFetcher(f func(context.Context) ([]byte, error)) {
	s.mu.Lock()
	s.fetch = f
	s.mu.Unlock()
}

// SetPublicKey 覆盖验签公钥（测试或自建部署使用）。
func (s *Service) SetPublicKey(pub ed25519.PublicKey) {
	s.mu.Lock()
	s.pubkey = pub
	s.mu.Unlock()
}

// Snapshot 返回当前快照的副本。
func (s *Service) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := s.snap
	out.Capabilities = append([]string(nil), s.snap.Capabilities...)
	out.Models = append([]string(nil), s.snap.Models...)
	return out
}

// Has 判断当前授权是否包含某个能力。
func (s *Service) Has(capability string) bool {
	return s.Snapshot().Has(capability)
}

// Refresh 拉取并应用最新授权；失败时保留当前快照。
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
		// 明文授权只在当前会话生效，不写缓存。
		snap.Verified = false
		s.set(snap)
		return s.Snapshot(), nil
	}

	claims, err := s.verify(remote.LicenseKey)
	if errors.Is(err, ErrNotVerified) {
		// 未配置公钥时无法验签：仍允许当前会话使用明文能力，但不落盘。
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

// LoadCache 从磁盘恢复已验签授权；成功返回 true。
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

// Reset 清空为企业授权之外的本地默认状态。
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
