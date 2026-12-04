package providers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// 出站凭据来源（P2-6）：订阅型账户优先用 OAuth，失败时可降级到 API Key。
const (
	CredentialModeOAuth  = "oauth"
	CredentialModeAPIKey = "api_key"
	CredentialModeNone   = "none"
)

// OAuthTokenInfo holds a cached OAuth token with its expiry.
type OAuthTokenInfo struct {
	AccessToken   string
	RefreshToken  string
	ExpiresAt     time.Time
	TokenType     string
	LastRefreshAt time.Time
}

// OAuthTokenStatus 是可安全展示给 UI 的令牌状态快照：只含时间与错误摘要，不含任何令牌/密钥明文。
type OAuthTokenStatus struct {
	ChannelID     string     `json:"channel_id"`
	Mode          string     `json:"mode"`
	Cached        bool       `json:"cached"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	ExpiresInSec  int64      `json:"expires_in_sec"`
	NeedsRefresh  bool       `json:"needs_refresh"`
	LastRefreshAt *time.Time `json:"last_refresh_at,omitempty"`
	LastAttemptAt *time.Time `json:"last_attempt_at,omitempty"`
	LastError     string     `json:"last_error,omitempty"`
}

// SubscriptionCredentials 是订阅型账户通道的凭据组合（P2-6）。
// APIKeyFallback 用于刷新失败时的降级；为空时刷新失败会明确报错而不是静默发出无认证请求。
type SubscriptionCredentials struct {
	ChannelID      string
	RefreshToken   string
	ClientID       string
	ClientSecret   string
	TokenURL       string
	APIKeyFallback string
}

// tokenStatus 记录最近一次刷新的时间与错误摘要，用于 UI 展示。
type tokenStatus struct {
	lastAttemptAt time.Time
	lastRefreshAt time.Time
	lastError     string
}

// ShouldRefresh returns true if the token is expired or will expire within the
// safety margin (default 60 s).
func (t *OAuthTokenInfo) ShouldRefresh(margin time.Duration) bool {
	if t == nil || t.AccessToken == "" {
		return true
	}
	return time.Until(t.ExpiresAt) <= margin
}

// OAuthTokenRefresher manages per-channel OAuth token refresh.
// It caches access tokens and refreshes them before expiry using the
// stored refresh token.
type OAuthTokenRefresher struct {
	mu         sync.RWMutex
	tokens     map[string]*OAuthTokenInfo // channelID → token info
	margin     time.Duration              // refresh safety margin
	httpClient *http.Client

	// Concurrent refreshes for the same channel are merged into one, preventing the provider from
	// revoking the token because the refresh token is reused (CL-11).
	refreshMu  sync.Mutex
	refreshing map[string]*refreshCall

	// persistFn writes a rotated refresh token back to persistent storage (keychain).
	persistFn func(channelID, refreshToken string) error

	// status 记录每个通道最近一次刷新结果（P2-6），只用于状态展示，不保存令牌本身。
	status map[string]tokenStatus
}

// refreshCall represents an in-progress refresh whose result is shared by waiting callers.
type refreshCall struct {
	done  chan struct{}
	token *OAuthTokenInfo
	err   error
}

// SetRefreshTokenPersist installs the write-back hook used after a refresh token rotation.
func (r *OAuthTokenRefresher) SetRefreshTokenPersist(fn func(channelID, refreshToken string) error) {
	r.mu.Lock()
	r.persistFn = fn
	r.mu.Unlock()
}

// NewOAuthTokenRefresher creates a new refresher with the given safety margin.
func NewOAuthTokenRefresher(margin time.Duration) *OAuthTokenRefresher {
	if margin <= 0 {
		margin = 60 * time.Second
	}
	return &OAuthTokenRefresher{
		tokens: make(map[string]*OAuthTokenInfo),
		margin: margin,
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
			// The refresh request body contains refresh_token/client_secret and 307/308 responses would replay it,
			// so do not follow any redirects (CL-S10).
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		refreshing: make(map[string]*refreshCall),
		status:     make(map[string]tokenStatus),
	}
}

// GetToken returns the cached token for the channel, or nil if none.
func (r *OAuthTokenRefresher) GetToken(channelID string) *OAuthTokenInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if t, ok := r.tokens[channelID]; ok {
		cp := *t
		return &cp
	}
	return nil
}

// SetToken caches a token for the channel (e.g. after initial OAuth flow).
func (r *OAuthTokenRefresher) SetToken(channelID string, token *OAuthTokenInfo) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if token == nil {
		delete(r.tokens, channelID)
		return
	}
	cp := *token
	r.tokens[channelID] = &cp
}

// EnsureValidToken returns a valid access token for the channel, refreshing
// if necessary. If no refresh token is available it returns the cached token
// as-is (the caller should handle a potentially expired token).
func (r *OAuthTokenRefresher) EnsureValidToken(channelID, refreshToken, clientID, clientSecret, tokenURL string) (string, error) {
	cached := r.GetToken(channelID)
	if cached != nil && !cached.ShouldRefresh(r.margin) {
		return cached.AccessToken, nil
	}

	if refreshToken == "" || tokenURL == "" {
		if cached != nil {
			return cached.AccessToken, nil
		}
		return "", fmt.Errorf("no cached token and no refresh token for channel %s", channelID)
	}

	newToken, err := r.refreshShared(channelID, refreshToken, clientID, clientSecret, tokenURL)
	if err != nil {
		// 刷新失败时保留旧令牌的既有行为（调用方可能仍想尝试，或已有降级策略）。
		if cached != nil {
			return cached.AccessToken, nil
		}
		return "", fmt.Errorf("token refresh failed for channel %s: %w", channelID, err)
	}
	return newToken.AccessToken, nil
}

// RefreshNow 忽略缓存立即刷新一次（供 UI「立即刷新」按钮与排障使用）。
func (r *OAuthTokenRefresher) RefreshNow(channelID, refreshToken, clientID, clientSecret, tokenURL string) (*OAuthTokenInfo, error) {
	if refreshToken == "" || tokenURL == "" {
		return nil, fmt.Errorf("channel %s 未配置 refresh_token 或 token endpoint", channelID)
	}
	return r.refreshShared(channelID, refreshToken, clientID, clientSecret, tokenURL)
}

// ResolveCredentials 按「订阅账户优先、API Key 兜底」解析出站凭据（P2-6）：
//   - 未配置 OAuth 时直接返回 API Key（或 none）；
//   - 缓存令牌仍有效时直接复用，避免每次请求都打 token 端点；
//   - 刷新失败且没有可降级 API Key 时返回明确错误，避免静默发出无认证请求。
func (r *OAuthTokenRefresher) ResolveCredentials(cfg SubscriptionCredentials) (credential, mode string, err error) {
	if cfg.RefreshToken == "" || cfg.TokenURL == "" {
		if cfg.APIKeyFallback != "" {
			return cfg.APIKeyFallback, CredentialModeAPIKey, nil
		}
		return "", CredentialModeNone, nil
	}

	if cached := r.GetToken(cfg.ChannelID); cached != nil && !cached.ShouldRefresh(r.margin) {
		return cached.AccessToken, CredentialModeOAuth, nil
	}

	token, refreshErr := r.refreshShared(cfg.ChannelID, cfg.RefreshToken, cfg.ClientID, cfg.ClientSecret, cfg.TokenURL)
	if refreshErr == nil && token != nil && token.AccessToken != "" {
		return token.AccessToken, CredentialModeOAuth, nil
	}
	if cfg.APIKeyFallback != "" {
		return cfg.APIKeyFallback, CredentialModeAPIKey, nil
	}
	if refreshErr == nil {
		refreshErr = fmt.Errorf("token endpoint returned empty access_token")
	}
	return "", CredentialModeOAuth, fmt.Errorf("订阅账户令牌刷新失败，且未配置可降级的 API Key：%w", refreshErr)
}

// Status 返回通道的令牌状态快照（不含令牌明文）。mode 由调用方按通道配置补齐。
func (r *OAuthTokenRefresher) Status(channelID string) OAuthTokenStatus {
	status := OAuthTokenStatus{ChannelID: channelID}
	if token := r.GetToken(channelID); token != nil {
		status.Cached = true
		status.ExpiresInSec = int64(time.Until(token.ExpiresAt).Seconds())
		status.NeedsRefresh = token.ShouldRefresh(r.margin)
		if !token.ExpiresAt.IsZero() {
			expiresAt := token.ExpiresAt
			status.ExpiresAt = &expiresAt
		}
		if !token.LastRefreshAt.IsZero() {
			lastRefresh := token.LastRefreshAt
			status.LastRefreshAt = &lastRefresh
		}
	}
	r.mu.RLock()
	state, ok := r.status[channelID]
	r.mu.RUnlock()
	if ok {
		if !state.lastAttemptAt.IsZero() {
			attempted := state.lastAttemptAt
			status.LastAttemptAt = &attempted
		}
		if status.LastRefreshAt == nil && !state.lastRefreshAt.IsZero() {
			refreshed := state.lastRefreshAt
			status.LastRefreshAt = &refreshed
		}
		status.LastError = state.lastError
	}
	return status
}

// refreshShared 对同一通道的并发刷新做 singleflight 合并，避免 refresh token 被并发复用后被上游吊销（CL-11）。
// 失败时统一返回错误，是否回退旧令牌由调用方决定。
func (r *OAuthTokenRefresher) refreshShared(channelID, refreshToken, clientID, clientSecret, tokenURL string) (*OAuthTokenInfo, error) {
	r.refreshMu.Lock()
	if call, ok := r.refreshing[channelID]; ok {
		r.refreshMu.Unlock()
		<-call.done
		return call.token, call.err
	}
	call := &refreshCall{done: make(chan struct{})}
	r.refreshing[channelID] = call
	r.refreshMu.Unlock()

	newToken, err := r.refreshToken(channelID, refreshToken, clientID, clientSecret, tokenURL)

	r.refreshMu.Lock()
	delete(r.refreshing, channelID)
	r.refreshMu.Unlock()
	call.token, call.err = newToken, err
	close(call.done)

	if err != nil {
		return nil, err
	}
	return newToken, nil
}

// refreshToken performs an RFC 6749 §6 refresh_token exchange.
func (r *OAuthTokenRefresher) refreshToken(channelID, refreshToken, clientID, clientSecret, tokenURL string) (*OAuthTokenInfo, error) {
	info, err := r.exchangeRefreshToken(refreshToken, clientID, clientSecret, tokenURL)
	r.recordStatus(channelID, err)
	if err != nil {
		return nil, err
	}

	info.LastRefreshAt = time.Now()
	r.SetToken(channelID, info)
	// The provider rotated the refresh token: write it back to the keychain so the old token is not used after a restart (CL-11).
	if rt := info.RefreshToken; rt != refreshToken {
		r.mu.RLock()
		fn := r.persistFn
		r.mu.RUnlock()
		if fn != nil {
			_ = fn(channelID, rt)
		}
	}
	return info, nil
}

// recordStatus 记录刷新尝试时间与错误摘要，供 UI 展示（不保存令牌明文）。
func (r *OAuthTokenRefresher) recordStatus(channelID string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.status[channelID]
	state.lastAttemptAt = time.Now()
	if err != nil {
		state.lastError = err.Error()
	} else {
		state.lastError = ""
		state.lastRefreshAt = state.lastAttemptAt
	}
	r.status[channelID] = state
}

// exchangeRefreshToken 执行一次 RFC 6749 §6 refresh_token 交换。
func (r *OAuthTokenRefresher) exchangeRefreshToken(refreshToken, clientID, clientSecret, tokenURL string) (*OAuthTokenInfo, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {clientID},
	}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}

	resp, err := r.httpClient.PostForm(tokenURL, form)
	if err != nil {
		return nil, fmt.Errorf("token endpoint request failed: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token endpoint returned %d: %s", resp.StatusCode, string(body))
	}

	var result struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		TokenType    string `json:"token_type"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to parse token response: %w", err)
	}

	if result.AccessToken == "" {
		return nil, fmt.Errorf("token response missing access_token")
	}

	// Some providers issue a new refresh token; keep the old one if not.
	rt := result.RefreshToken
	if rt == "" {
		rt = refreshToken
	}

	info := &OAuthTokenInfo{
		AccessToken:  result.AccessToken,
		RefreshToken: rt,
		ExpiresAt:    time.Now().Add(time.Duration(result.ExpiresIn) * time.Second),
		TokenType:    result.TokenType,
	}
	if info.TokenType == "" {
		info.TokenType = "Bearer"
	}
	return info, nil
}

// RemoveToken deletes the cached token for a channel (e.g. on channel deletion).
func (r *OAuthTokenRefresher) RemoveToken(channelID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tokens, channelID)
	delete(r.status, channelID)
}
