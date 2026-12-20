package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/keychain"
)

// getPlatformToken / clearPlatformToken are package-level vars so unit tests can override the
// system keychain without touching real credentials (mirrors savePlatformToken in oauth.go).
var (
	getPlatformToken   = keychain.GetPlatformToken
	clearPlatformToken = keychain.ClearPlatformToken
)

type AuthInfo struct {
	IsLoggedIn  bool    `json:"is_logged_in"`
	UserID      *string `json:"user_id"`
	Email       *string `json:"email"`
	LastLoginAt *string `json:"last_login_at"`
}

type Service struct {
	mu           sync.RWMutex
	info         AuthInfo
	token        string
	oauthRunning bool

	// Free channel usage reporting: provider_id -> catalog row id, refreshed in the background
	// of the first served request after the TTL expires.
	freeChannelMu    sync.Mutex
	freeChannelIDs   map[string]int
	freeChannelIDsAt time.Time
	// freeAccess is the access snapshot of the most recent free-channel
	// catalog fetch (R2-D5 pre-flight): provider_id -> lock/quota state.
	freeAccessMu sync.RWMutex
	freeAccess   map[string]freeChannelAccess
	// firstSuccessOnce keeps the activation event to one per process.
	firstSuccessOnce sync.Once
}

// UseEphemeralCredentials makes the auth service use only in-process in-memory credentials: it neither reads nor writes the system keychain.
// It is intended only for headless/automation process isolation, avoiding tests reading or writing the user's real credentials; the production desktop process never calls it.
func UseEphemeralCredentials() {
	getPlatformToken = func() (string, error) { return "", nil }
	savePlatformToken = func(string) error { return nil }
	clearPlatformToken = func() error { return nil }
}

func NewService() *Service {
	token, _ := getPlatformToken()
	svc := &Service{
		info:  AuthInfo{IsLoggedIn: false},
		token: token,
	}
	if token != "" {
		claims := decodeTokenClaims(token)
		userID := claims.UserID
		if userID == "" {
			userID = svc.extractUserID(token)
		}
		svc.info = AuthInfo{
			IsLoggedIn: true,
			UserID:     &userID,
		}
		persisted := loadPersistedAuthState()
		email := claims.Email
		if email == "" {
			email = persisted.Email
		}
		if email != "" {
			svc.info.Email = &email
		}
		if persisted.LastLoginAt != "" {
			last := persisted.LastLoginAt
			svc.info.LastLoginAt = &last
		}
	}
	return svc
}

func (s *Service) Login(email, password string) error {
	token, err := s.callPlatformLogin(email, password)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.applyLoginLocked(token, email)
	_ = savePlatformToken(token)

	return nil
}

func (s *Service) Logout() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.info = AuthInfo{IsLoggedIn: false}
	s.token = ""
	_ = clearPlatformToken()
	clearPersistedAuthState()
	return nil
}

func (s *Service) GetAuthState() AuthInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.info
}

func (s *Service) IsLoggedIn() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.info.IsLoggedIn
}

func (s *Service) GetPlatformToken() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.token
}

func (s *Service) callPlatformLogin(email, password string) (string, error) {
	payload, err := json.Marshal(map[string]string{
		"email":    email,
		"password": password,
	})
	if err != nil {
		return "", err
	}

	req, err := http.NewRequest(http.MethodPost, platformAPIBaseURL()+"/auth/login", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var result struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		if result.Error == "" {
			result.Error = "platform login failed"
		}
		return "", errors.New(result.Error)
	}
	if result.AccessToken == "" {
		return "", errors.New("platform returned empty access token")
	}
	return result.AccessToken, nil
}

// tokenClaims carries the display-relevant claims of a platform JWT.
type tokenClaims struct {
	UserID string `json:"user_id"`
	Email  string `json:"email"`
}

// decodeTokenClaims best-effort parses a JWT payload WITHOUT verifying the
// signature. It only feeds display state (which account is signed in); the
// server verifies the token on every request, so a forged payload gains
// nothing beyond a wrong label in the UI.
func decodeTokenClaims(token string) tokenClaims {
	var claims tokenClaims
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return claims
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		payload, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return claims
		}
	}
	_ = json.Unmarshal(payload, &claims)
	return claims
}

// persistedAuthState is the non-secret display state kept next to the
// keychain token: who is signed in and when they last signed in, so the
// settings and home pages can show both after a restart. The token itself
// never touches this file — it stays in the system keychain.
type persistedAuthState struct {
	Email       string `json:"email"`
	LastLoginAt string `json:"last_login_at"`
}

// authStateFilePath resolves the persistence file; a package var so tests
// can redirect it (mirrors savePlatformToken).
var authStateFilePath = defaultAuthStateFilePath

func defaultAuthStateFilePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".seasagi", "auth_state.json")
}

func loadPersistedAuthState() persistedAuthState {
	var st persistedAuthState
	path := authStateFilePath()
	if path == "" {
		return st
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return st
	}
	_ = json.Unmarshal(data, &st)
	return st
}

func savePersistedAuthState(st persistedAuthState) {
	path := authStateFilePath()
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	data, err := json.Marshal(st)
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o600)
}

func clearPersistedAuthState() {
	if path := authStateFilePath(); path != "" {
		_ = os.Remove(path)
	}
}

// applyLoginLocked records a successful login: it fills s.info from the
// token claims (an explicit email wins), stamps the login time and persists
// the display state. The caller must hold s.mu.
func (s *Service) applyLoginLocked(token, email string) {
	claims := decodeTokenClaims(token)
	userID := claims.UserID
	if userID == "" {
		userID = s.extractUserID(token)
	}
	if email == "" {
		email = claims.Email
	}
	now := time.Now().Format(time.RFC3339)
	info := AuthInfo{
		IsLoggedIn:  true,
		UserID:      &userID,
		LastLoginAt: &now,
	}
	if email != "" {
		info.Email = &email
	}
	s.info = info
	s.token = token
	savePersistedAuthState(persistedAuthState{Email: email, LastLoginAt: now})
}

func (s *Service) extractUserID(token string) string {
	if token == "" {
		return ""
	}
	if len(token) <= 8 {
		return token
	}
	return token[:8]
}

func (s *Service) FetchPlatformChannels(ctx context.Context) ([]map[string]interface{}, error) {
	if !s.IsLoggedIn() {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, platformAPIBaseURL()+"/channels", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.GetPlatformToken())

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result struct {
		Data  []map[string]interface{} `json:"data"`
		Error string                   `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if result.Error == "" {
			result.Error = "fetch platform channels failed"
		}
		return nil, errors.New(result.Error)
	}
	return result.Data, nil
}

// FetchFreeChannels fetches the free channel seed list from the enterprise server (preferred) or the platform API.
// The enterprise server is preferred when ENTERPRISE_API_BASE_URL is configured; its public endpoint also serves
// anonymous guests so they can see which channels exist before signing in.
// The optional region (e.g. "CN") lets the server apply region/compliance policies (P2-4).
func (s *Service) FetchFreeChannels(ctx context.Context, region ...string) ([]map[string]interface{}, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	callerRegion := ""
	if len(region) > 0 {
		callerRegion = region[0]
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	// Prefer fetching from the enterprise server. The public endpoint accepts anonymous callers and returns
	// locked entries (empty base_url) for channels above the caller's access tier, so guests can browse.
	enterpriseURL := enterpriseAPIBaseURL()
	if enterpriseURL != "" {
		data, err := s.fetchFreeChannelsFromPath(reqCtx, enterpriseURL, "/public/free-channels", callerRegion)
		// An "empty list" returned by the enterprise side is also a valid result (the admin has not released any channel yet), and must not fall back to the platform API,
		// otherwise enterprise users would see the platform's built-in catalog, inconsistent with their audit results.
		if err == nil {
			if data == nil {
				data = []map[string]interface{}{}
			}
			s.cacheFreeChannelAccess(data)
			return data, nil
		}
		// Fall back to the platform API only when the enterprise-side request fails.
	}

	// The open-source platform endpoint requires a signed-in user.
	if !s.IsLoggedIn() {
		return []map[string]interface{}{}, nil
	}
	data, err := s.fetchFreeChannelsFrom(reqCtx, platformAPIBaseURL())
	if err == nil {
		s.cacheFreeChannelAccess(data)
	}
	return data, err
}

// freeChannelAccess is one catalog entry's gating state, as served by
// the platform: locked entries, non-open access states, and metered
// entries whose remaining quota hit zero all mean "do not dispatch".
type freeChannelAccess struct {
	locked         bool
	state          string
	quotaLimit     float64
	quotaRemaining float64
}

func (a freeChannelAccess) blocked() bool {
	if a.locked {
		return true
	}
	switch a.state {
	case "exhausted", "ended", "not_started", "region_blocked", "upgrade_required", "login_required":
		return true
	}
	return a.quotaLimit > 0 && a.quotaRemaining <= 0
}

// cacheFreeChannelAccess snapshots the gating fields of a fetched
// catalog for the gateway's pre-flight check (R2-D5).
func (s *Service) cacheFreeChannelAccess(entries []map[string]interface{}) {
	next := make(map[string]freeChannelAccess, len(entries))
	for _, e := range entries {
		provider, _ := e["provider_id"].(string)
		if provider == "" {
			continue
		}
		var acc freeChannelAccess
		acc.locked, _ = e["locked"].(bool)
		acc.state, _ = e["access_state"].(string)
		acc.quotaLimit, _ = e["quota_limit"].(float64)
		acc.quotaRemaining, _ = e["quota_remaining"].(float64)
		next[provider] = acc
	}
	s.freeAccessMu.Lock()
	s.freeAccess = next
	s.freeAccessMu.Unlock()
}

// FreeChannelBlocked reports whether the most recent catalog snapshot
// marks this provider's free channel unusable. Providers missing from
// the snapshot are NOT blocked: the snapshot may be stale or never
// fetched, and a missing entry must not break routing.
func (s *Service) FreeChannelBlocked(providerID string) bool {
	s.freeAccessMu.RLock()
	defer s.freeAccessMu.RUnlock()
	acc, ok := s.freeAccess[providerID]
	return ok && acc.blocked()
}

// FetchEnterpriseChannels fetches the channel list from the enterprise server (including provider_type, base_url, and models).
func (s *Service) FetchEnterpriseChannels(ctx context.Context) ([]map[string]interface{}, error) {
	if !s.IsLoggedIn() {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	enterpriseURL := enterpriseAPIBaseURL()
	if enterpriseURL == "" {
		return nil, nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, enterpriseURL+"/channels", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.GetPlatformToken())

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result struct {
		Data  []map[string]interface{} `json:"data"`
		Error string                   `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if result.Error == "" {
			result.Error = "fetch enterprise channels failed"
		}
		return nil, errors.New(result.Error)
	}
	return result.Data, nil
}

// fetchFreeChannelsFrom fetches the free channel seed list from the given base URL.
func (s *Service) fetchFreeChannelsFrom(ctx context.Context, baseURL string) ([]map[string]interface{}, error) {
	return s.fetchFreeChannelsFromPath(ctx, baseURL, "/free-channels", "")
}

// fetchFreeChannelsFromPath fetches the free channel list from baseURL+path.
// The token is attached only when present, so the enterprise public endpoint also works for anonymous guests.
// region, when set, is forwarded as ?region= so the server can apply compliance policies.
func (s *Service) fetchFreeChannelsFromPath(ctx context.Context, baseURL, path, region string) ([]map[string]interface{}, error) {
	endpoint := strings.TrimRight(baseURL, "/") + path
	if region = strings.TrimSpace(region); region != "" {
		endpoint += "?region=" + url.QueryEscape(region)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if token := s.GetPlatformToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result struct {
		Data  []map[string]interface{} `json:"data"`
		Error string                   `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if result.Error == "" {
			result.Error = "fetch free channels failed"
		}
		return nil, errors.New(result.Error)
	}
	return result.Data, nil
}

// FetchModelCatalog fetches the model catalog from the enterprise server.
// It returns each model's metadata (provider, display_name, capabilities, price, etc.),
// so the channel config page can auto-complete available models by provider.
func (s *Service) FetchModelCatalog(ctx context.Context) ([]map[string]interface{}, error) {
	if !s.IsLoggedIn() {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	enterpriseURL := enterpriseAPIBaseURL()
	if enterpriseURL == "" {
		return nil, nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, enterpriseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.GetPlatformToken())

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result struct {
		Data  []map[string]interface{} `json:"data"`
		Error string                   `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if result.Error == "" {
			result.Error = "fetch model catalog failed"
		}
		return nil, errors.New(result.Error)
	}
	return result.Data, nil
}

// FetchModelIndex fetches the public AI model index leaderboard (enterprise server preferred, falling back to the open-source platform API).
// This endpoint is public informational content and requires no login; when category is empty the server returns the overall leaderboard.
func (s *Service) FetchModelIndex(ctx context.Context, category string) (map[string]interface{}, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	base := enterpriseAPIBaseURL()
	if base == "" {
		base = platformAPIBaseURL()
	}
	endpoint := base + "/model-index"
	if category != "" {
		endpoint += "?category=" + url.QueryEscape(category)
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if s.GetPlatformToken() != "" {
		req.Header.Set("Authorization", "Bearer "+s.GetPlatformToken())
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result struct {
		Data  map[string]interface{} `json:"data"`
		Error string                 `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if result.Error == "" {
			result.Error = "fetch model index failed"
		}
		return nil, errors.New(result.Error)
	}
	return result.Data, nil
}

func (s *Service) PlatformAPIBaseURL() string {
	return platformAPIBaseURL()
}

func platformAPIBaseURL() string {
	if value := os.Getenv("PLATFORM_API_BASE_URL"); value != "" {
		return value
	}
	if value := getConfiguredBaseURL(); value != "" {
		return value
	}
	return "https://SeasAGI.ai/api/v1"
}

// enterpriseAPIBaseURL returns the enterprise server API base URL.
// It is configured via the ENTERPRISE_API_BASE_URL environment variable; when unset it returns an empty string (meaning use the open-source platform API).
func enterpriseAPIBaseURL() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv("ENTERPRISE_API_BASE_URL")), "/")
}
