package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"runtime"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/keychain"
)

// OAuthProvider is a third-party login method configured on the server.
type OAuthProvider struct {
	Name     string `json:"name"`
	ClientID string `json:"client_id"`
}

const oauthHTTPTimeout = 8 * time.Second

// oauthLoginTimeout / oauthPollInterval are package-level vars so unit tests can override them.
var (
	oauthLoginTimeout = 5 * time.Minute
	oauthPollInterval = time.Second
)

// FetchOAuthProviders fetches the third-party login methods configured on the enterprise server (used by the frontend to render buttons dynamically).
// When ENTERPRISE_API_BASE_URL is not configured, it returns an empty list and the register/login pages do not show third-party login buttons.
func (s *Service) FetchOAuthProviders() ([]OAuthProvider, error) {
	base := enterpriseAPIBaseURL()
	if base == "" {
		return nil, nil
	}

	reqCtx, cancel := context.WithTimeout(context.Background(), oauthHTTPTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, base+"/auth/oauth/providers", nil)
	if err != nil {
		return nil, err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result struct {
		Providers []OAuthProvider `json:"providers"`
		Error     string          `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if result.Error == "" {
			result.Error = "fetch oauth providers failed"
		}
		return nil, fmt.Errorf("%s", result.Error)
	}
	return result.Providers, nil
}

// StartOAuthLogin runs the third-party OAuth login flow mediated by the enterprise server:
// 1. Request the enterprise server to create an authorization session and get the authorize redirect URL to open in the browser;
// 2. Open the browser at the enterprise server's authorize redirect page (the enterprise server 302s to Google/GitHub, then on callback exchanges the code and issues a platform JWT);
// 3. Poll the enterprise server for the login state and persist it.
func (s *Service) StartOAuthLogin(providerName string) error {
	if providerName != "google" && providerName != "github" {
		return fmt.Errorf("unsupported oauth provider: %s", providerName)
	}

	s.mu.Lock()
	if s.oauthRunning {
		s.mu.Unlock()
		return fmt.Errorf("oauth login already in progress")
	}
	s.oauthRunning = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.oauthRunning = false
		s.mu.Unlock()
	}()

	sessionID, authorizeURL, err := s.authorizeOAuth(providerName)
	if err != nil {
		return err
	}

	if err := openBrowser(authorizeURL); err != nil {
		return fmt.Errorf("open browser: %w", err)
	}

	token, err := s.pollOAuthToken(sessionID)
	if err != nil {
		return err
	}

	userID := s.extractUserID(token)
	s.mu.Lock()
	s.info = AuthInfo{
		IsLoggedIn: true,
		UserID:     &userID,
	}
	s.token = token
	s.mu.Unlock()
	_ = savePlatformToken(token)

	return nil
}

// authorizeOAuth requests the enterprise server to create an OAuth session and returns the session ID and the authorize redirect URL to open in the browser.
func (s *Service) authorizeOAuth(provider string) (sessionID, authorizeURL string, err error) {
	base := enterpriseAPIBaseURL()
	if base == "" {
		return "", "", fmt.Errorf("enterprise api base url is not configured")
	}

	payload, err := json.Marshal(map[string]string{"provider": provider})
	if err != nil {
		return "", "", err
	}

	req, err := http.NewRequest(http.MethodPost, base+"/auth/oauth/authorize", bytes.NewReader(payload))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	var result struct {
		SessionID    string `json:"session_id"`
		AuthorizeURL string `json:"authorize_url"`
		Error        string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", "", err
	}
	if resp.StatusCode >= 400 {
		if result.Error == "" {
			result.Error = "oauth authorize failed"
		}
		return "", "", fmt.Errorf("%s", result.Error)
	}
	if result.SessionID == "" || result.AuthorizeURL == "" {
		return "", "", fmt.Errorf("oauth authorize returned empty session")
	}
	return result.SessionID, result.AuthorizeURL, nil
}

// pollOAuthToken polls the server until authorization completes, fails, or times out, returning the platform JWT.
func (s *Service) pollOAuthToken(sessionID string) (string, error) {
	deadline := time.Now().Add(oauthLoginTimeout)
	for {
		token, done, err := s.pollOnce(sessionID)
		if err != nil {
			return "", err
		}
		if done {
			return token, nil
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("oauth login timed out")
		}
		time.Sleep(oauthPollInterval)
	}
}

// pollOnce performs a single poll. When done is true, token carries the platform JWT (completed) or err explains the failure.
func (s *Service) pollOnce(sessionID string) (token string, done bool, err error) {
	base := enterpriseAPIBaseURL()
	if base == "" {
		return "", false, fmt.Errorf("enterprise api base url is not configured")
	}

	payload, err := json.Marshal(map[string]string{"session_id": sessionID})
	if err != nil {
		return "", false, err
	}

	req, err := http.NewRequest(http.MethodPost, base+"/auth/oauth/poll", bytes.NewReader(payload))
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()

	var result struct {
		Status      string `json:"status"`
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", false, err
	}
	if resp.StatusCode >= 400 {
		if result.Error == "" {
			result.Error = "oauth poll failed"
		}
		return "", false, fmt.Errorf("%s", result.Error)
	}
	switch result.Status {
	case "completed":
		if result.AccessToken == "" {
			return "", false, fmt.Errorf("platform returned empty access token")
		}
		return result.AccessToken, true, nil
	case "failed":
		if result.Error == "" {
			result.Error = "oauth authorization failed"
		}
		return "", false, fmt.Errorf("%s", result.Error)
	default:
		return "", false, nil
	}
}

// savePlatformToken / openBrowser are package-level vars so unit tests can override them.
var savePlatformToken = keychain.SavePlatformToken

var openBrowser = func(rawURL string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", rawURL).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL).Start()
	default:
		return exec.Command("xdg-open", rawURL).Start()
	}
}
