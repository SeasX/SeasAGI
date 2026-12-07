package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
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
	IsLoggedIn bool    `json:"is_logged_in"`
	UserID     *string `json:"user_id"`
	Email      *string `json:"email"`
}

type Service struct {
	mu           sync.RWMutex
	info         AuthInfo
	token        string
	oauthRunning bool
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
		userID := svc.extractUserID(token)
		svc.info = AuthInfo{
			IsLoggedIn: true,
			UserID:     &userID,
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

	userID := s.extractUserID(token)
	s.info = AuthInfo{
		IsLoggedIn: true,
		UserID:     &userID,
		Email:      &email,
	}
	s.token = token
	_ = savePlatformToken(token)

	return nil
}

func (s *Service) Logout() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.info = AuthInfo{IsLoggedIn: false}
	s.token = ""
	_ = clearPlatformToken()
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
// The enterprise server is preferred when ENTERPRISE_API_BASE_URL is configured, falling back to the open-source platform API.
func (s *Service) FetchFreeChannels(ctx context.Context) ([]map[string]interface{}, error) {
	if !s.IsLoggedIn() {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	// Prefer fetching from the enterprise server
	enterpriseURL := enterpriseAPIBaseURL()
	if enterpriseURL != "" {
		data, err := s.fetchFreeChannelsFrom(reqCtx, enterpriseURL)
		// An "empty list" returned by the enterprise side is also a valid result (the admin has not released any channel yet), and must not fall back to the platform API,
		// otherwise enterprise users would see the platform's built-in catalog, inconsistent with their audit results.
		if err == nil {
			if data == nil {
				data = []map[string]interface{}{}
			}
			return data, nil
		}
		// Fall back to the platform API only when the enterprise-side request fails.
	}

	// Fallback: fetch from the open-source platform API
	return s.fetchFreeChannelsFrom(reqCtx, platformAPIBaseURL())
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/free-channels", nil)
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
	return "https://seasagi.seasx.ai/api/v1"
}

// enterpriseAPIBaseURL returns the enterprise server API base URL.
// It is configured via the ENTERPRISE_API_BASE_URL environment variable; when unset it returns an empty string (meaning use the open-source platform API).
func enterpriseAPIBaseURL() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv("ENTERPRISE_API_BASE_URL")), "/")
}
