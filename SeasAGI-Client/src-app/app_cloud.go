package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/auth"
	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/gateway"
	"github.com/SeasAGI/SeasAGI-Client/internal/keychain"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/mitm"
)

func (a *App) CreateCheckoutSession(planID string, quantity ...int) (map[string]any, error) {
	if !a.authSvc.IsLoggedIn() {
		return nil, fmt.Errorf("not logged in")
	}

	qty := 1
	if len(quantity) > 0 && quantity[0] > 1 {
		qty = quantity[0]
	}

	body := map[string]any{"plan_id": planID, "quantity": qty}
	bodyBytes, _ := json.Marshal(body)

	apiBase := a.authSvc.PlatformAPIBaseURL()
	reqCtx, cancel := context.WithTimeout(a.ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, apiBase+"/checkout/create", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.authSvc.GetPlatformToken())

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)

	if resp.StatusCode >= 400 {
		errMsg := "create checkout session failed"
		if result != nil {
			if e, ok := result["error"].(string); ok {
				errMsg = e
			}
		}
		return nil, errors.New(errMsg)
	}
	return result, nil
}

func (a *App) Login(email, password string) error {
	if err := a.authSvc.Login(email, password); err != nil {
		return err
	}
	return a.afterPlatformLogin()
}

// afterPlatformLogin common handling after a successful login: pull platform channels, cloud sync, start the gateway.
func (a *App) afterPlatformLogin() error {
	platformChannels, err := a.authSvc.FetchPlatformChannels(a.ctx)
	if err != nil {
		return err
	}

	if err := a.configSvc.UpsertPlatformChannels(convertPlatformChannels(platformChannels)); err != nil {
		return err
	}

	// Sync local data to cloud (best-effort)
	_ = a.syncLocalDataToCloud()

	// P4-24: Sync the enterprise-delivered MITM routing rules immediately after login (best-effort).
	go func() {
		token := ""
		if a.authSvc.IsLoggedIn() {
			token = a.authSvc.GetPlatformToken()
		}
		if err := mitm.FetchRoutingRulesFromEnterprise(a.ctx, token); err != nil {
			logging.Debugf("fetch enterprise mitm routing rules after login: %v", err)
		}
	}()

	if !a.gatewaySvc.IsRunning() {
		go a.gatewaySvc.Start(a.ctx)
	}
	return nil
}

// GetOAuthProviders gets the third-party login methods configured on the server.
func (a *App) GetOAuthProviders() ([]auth.OAuthProvider, error) {
	return a.authSvc.FetchOAuthProviders()
}

// StartOAuthLogin initiates third-party OAuth login:
// request the server to create an authorization session -> open the browser on the server's authorization redirect page (the server 302s to Google/GitHub)
// -> poll the server for the login state.
func (a *App) StartOAuthLogin(provider string) error {
	if err := a.authSvc.StartOAuthLogin(provider); err != nil {
		return err
	}
	return a.afterPlatformLogin()
}

func (a *App) Logout() error {
	a.gatewaySvc.Stop()

	// Sync local data before clearing auth, unless user is not logged in
	if a.authSvc.IsLoggedIn() {
		if err := a.syncLocalDataToCloud(); err != nil {
			// Best-effort: don't block logout
		}
	}

	if err := a.authSvc.Logout(); err != nil {
		return err
	}
	// F-2-5: Clear the selected Grant on logout, so the previous account's market credentials are not reused after switching accounts.
	_ = a.configSvc.SetSelectedGrant("", "")
	return a.configSvc.ClearPlatformChannels()
}

func (a *App) SyncLocalDataToCloud() error {
	return a.syncLocalDataToCloud()
}

func (a *App) syncLocalDataToCloud() error {
	if !a.authSvc.IsLoggedIn() {
		return fmt.Errorf("not logged in")
	}

	// Sync local custom channels
	channels, _ := a.configSvc.ListChannels()
	var customChannels []map[string]any
	for _, ch := range channels {
		if ch.ChannelType == "custom" {
			customChannels = append(customChannels, map[string]any{
				"channel_id":    ch.ChannelID,
				"display_name":  ch.DisplayName,
				"provider_type": ch.ProviderType,
				"base_url":      ch.BaseURL,
				"channel_type":  ch.ChannelType,
				"models":        ch.Models,
				"enabled":       ch.Enabled,
			})
		}
	}
	if len(customChannels) > 0 {
		_, err := a.SyncCustomChannelsToCloud(customChannels)
		if err != nil {
			return fmt.Errorf("sync channels: %w", err)
		}
	}

	// Sync local combos
	combos := a.configSvc.ListModelCombos()
	for _, combo := range combos {
		stepsJSON, _ := json.Marshal(combo.Steps)
		_, _ = a.PushCloudCombo(combo.LogicalName, combo.DisplayName, combo.Description,
			combo.Strategy, combo.StickyUses, combo.QuickStrategy,
			combo.TaskProfile, string(stepsJSON))
	}

	return nil
}

func (a *App) GetAuthState() auth.AuthInfo {
	return a.authSvc.GetAuthState()
}

// SyncAssetsToCloud syncs locally listable assets (including credentials) to the enterprise asset registry.
// The enterprise encrypts them with KMS envelope encryption and stores them immediately; the client keeps no extra copy.
func (a *App) SyncAssetsToCloud(assets []map[string]any) (map[string]any, error) {
	if !a.authSvc.IsLoggedIn() {
		return nil, fmt.Errorf("not logged in")
	}

	baseURL := a.configSvc.GetPlatformAPIBaseURL()
	token := a.authSvc.GetPlatformToken()

	bodyBytes, err := json.Marshal(map[string]any{"assets": assets})
	if err != nil {
		return nil, fmt.Errorf("failed to encode assets: %w", err)
	}

	req, err := http.NewRequestWithContext(a.ctx, http.MethodPost,
		baseURL+"/user-assets/sync", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if resp.StatusCode >= 400 {
		errMsg, _ := result["error"].(string)
		return nil, fmt.Errorf("server error (%d): %s", resp.StatusCode, errMsg)
	}
	return result, nil
}

// ListMyAssets pulls the enterprise asset registry (credentials are not returned).
func (a *App) ListMyAssets() ([]map[string]any, error) {
	if !a.authSvc.IsLoggedIn() {
		return nil, fmt.Errorf("not logged in")
	}

	baseURL := a.configSvc.GetPlatformAPIBaseURL()
	token := a.authSvc.GetPlatformToken()

	req, err := http.NewRequestWithContext(a.ctx, http.MethodGet, baseURL+"/user-assets", nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	var payload struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("server returned %d", resp.StatusCode)
	}
	return payload.Data, nil
}

// ExportLocalAssets generates a listable asset manifest from local channels (including encrypted credentials and fingerprints).
//
// Fingerprint = first 16 bytes of SHA-256(api_key) in hex, irreversible, used only by the enterprise to identify the same credential;
// this lets the enterprise complete "unique registration and ownership verification of the same asset" without knowing the plaintext.
// Credentials only travel through the platform RSA-OAEP public key envelope (api_key_enc): if the public key is unavailable or encryption fails, the whole operation fails,
// never falling back to plaintext (CL-S15); OAuth session-type channels carry no credentials and only register asset metadata.
func (a *App) ExportLocalAssets() ([]map[string]any, error) {
	// Use controlled credential reads (keychain); the masked channel list contains no keys and will export an empty manifest.
	channels, err := a.configSvc.ListChannelsWithCredentials()
	if err != nil {
		return nil, err
	}

	assets := make([]map[string]any, 0, len(channels))
	// Fetch the platform public key on demand: login state / an available public key is required only when an API key must be uploaded.
	var pubKey *rsa.PublicKey
	for _, ch := range channels {
		key := strings.TrimSpace(ch.APIKey)
		if key == "" && len(ch.APIKeys) > 0 {
			key = strings.TrimSpace(ch.APIKeys[0])
		}
		if strings.TrimSpace(ch.BaseURL) == "" || !ch.Enabled {
			continue
		}
		// OAuth session-type channels have no API key: they can only be delivered via A-side node mode, keeping credentials off this machine.
		if key == "" {
			if strings.TrimSpace(ch.OAuthRefreshToken) == "" {
				continue
			}
			sum := sha256.Sum256([]byte("oauth:" + ch.ChannelID))
			assets = append(assets, map[string]any{
				"token_fingerprint": hex.EncodeToString(sum[:16]),
				"label":             ch.DisplayName,
				"provider_type":     ch.ProviderType,
				"wire_protocol":     wireProtocolForChannel(ch),
				"auth_type":         "oauth",
				"base_url":          strings.TrimRight(ch.BaseURL, "/"),
				"models":            ch.Models,
			})
			continue
		}
		sum := sha256.Sum256([]byte(key))
		if pubKey == nil {
			pubKey, err = a.fetchAssetPublicKey()
			if err != nil {
				return nil, fmt.Errorf("refusing to export assets without platform encryption key: %w", err)
			}
		}
		enc, err := encryptWithPublicKey(pubKey, key)
		if err != nil {
			return nil, fmt.Errorf("encrypt credential for channel %s: %w", ch.ChannelID, err)
		}
		if enc == "" {
			return nil, fmt.Errorf("encrypt credential for channel %s: empty ciphertext", ch.ChannelID)
		}
		assets = append(assets, map[string]any{
			"token_fingerprint": hex.EncodeToString(sum[:16]),
			"label":             ch.DisplayName,
			"provider_type":     ch.ProviderType,
			"wire_protocol":     wireProtocolForChannel(ch),
			"auth_type":         "api_key",
			"base_url":          strings.TrimRight(ch.BaseURL, "/"),
			"models":            ch.Models,
			"api_key_enc":       enc,
		})
	}
	return assets, nil
}

// fetchAssetPublicKey gets the enterprise asset public key (RSA-OAEP-SHA256).
func (a *App) fetchAssetPublicKey() (*rsa.PublicKey, error) {
	status, body, err := a.authSvc.DoPlatformRequest(http.MethodGet, "/user-assets/pubkey", nil)
	if err != nil || status >= 400 {
		return nil, fmt.Errorf("asset public key unavailable")
	}
	var payload struct {
		Data struct {
			PublicKey string `json:"public_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	block, _ := pem.Decode([]byte(payload.Data.PublicKey))
	if block == nil {
		return nil, fmt.Errorf("invalid public key pem")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("unexpected public key type")
	}
	return pub, nil
}

func encryptWithPublicKey(pub *rsa.PublicKey, plain string) (string, error) {
	if pub == nil || plain == "" {
		return "", fmt.Errorf("public key unavailable")
	}
	ciphertext, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, []byte(plain), nil)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// marketNodeSecretName is the key name of the A-side node shared secret in the system keychain (never written to a config file).
const marketNodeSecretName = "market_node_secret"

// marketNodeE2EKeyName is the keychain entry holding the node's
// X25519 private key for end-to-end encrypted market calls (TM-18).
// Only the public half ever leaves this machine (node registration).
const marketNodeE2EKeyName = "market_node_e2e_key"

// nodeHeartbeatRunning ensures only one node heartbeat goroutine runs per process.
var nodeHeartbeatRunning int32

// RegisterMarketNode registers (or updates) the A-side node and starts the heartbeat.
//
// The node address must be one the user fills in that the enterprise relay can reach (public Tunnel address or intranet reverse proxy);
// the shared secret is written only to the system keychain; the enterprise stores only the node_id and the hashed forwarding key.
func (a *App) RegisterMarketNode(nodeURL string, models, protocols []string) (map[string]any, error) {
	nodeURL = strings.TrimRight(strings.TrimSpace(nodeURL), "/")
	if nodeURL == "" {
		return nil, fmt.Errorf("node URL is required")
	}
	if !strings.HasPrefix(nodeURL, "http://") && !strings.HasPrefix(nodeURL, "https://") {
		return nil, fmt.Errorf("node URL must start with http:// or https://")
	}

	return a.registerMarketNodeCommon(nodeURL, "url", models, protocols)
}

// RegisterTunnelMarketNode registers the node in TM-4 outbound-tunnel
// mode: no public URL is needed — this client dials out to the relay
// and serves market requests over that connection.
func (a *App) RegisterTunnelMarketNode(models, protocols []string) (map[string]any, error) {
	return a.registerMarketNodeCommon("", "tunnel", models, protocols)
}

func (a *App) registerMarketNodeCommon(nodeURL, transport string, models, protocols []string) (map[string]any, error) {
	data, err := a.registerNodeOnPlatform(nodeURL, transport, models, protocols)
	if err != nil {
		return nil, err
	}
	if nodeID, _ := data["node_id"].(string); nodeID != "" {
		cfg := config.MarketNodeConfig{
			NodeID:        nodeID,
			NodeURL:       nodeURL,
			Transport:     transport,
			ListenPort:    a.gatewaySvc.GetListenPort(),
			Models:        models,
			WireProtocols: protocols,
			Enabled:       true,
			E2ERequired:   a.configSvc.GetMarketNodeConfig().E2ERequired,
		}
		if err := a.configSvc.SetMarketNodeConfig(cfg); err != nil {
			return nil, err
		}
	}
	a.startNodeHeartbeat()
	a.startNodeTunnel()
	return a.GetMarketNodeStatus(), nil
}

// GetMarketNodeStatus returns the local node configuration and platform-side registration status.
func (a *App) GetMarketNodeStatus() map[string]any {
	cfg := a.configSvc.GetMarketNodeConfig()
	out := map[string]any{
		"enabled":         cfg.Enabled && gateway.NodeSecretConfigured(),
		"node_id":         cfg.NodeID,
		"node_url":        cfg.NodeURL,
		"transport":       cfg.Transport,
		"models":          cfg.Models,
		"wire_protocols":  cfg.WireProtocols,
		"listen_port":     a.gatewaySvc.GetListenPort(),
		"gateway_running": a.gatewaySvc.IsRunning(),
		"e2e_required":    cfg.E2ERequired,
		"e2e_pubkey":      gateway.NodeE2EPublicKey(),
	}
	if a.authSvc.IsLoggedIn() {
		if status, body, err := a.authSvc.DoPlatformRequest(http.MethodGet, "/nodes/me", nil); err == nil && status < 400 {
			var payload struct {
				Data map[string]any `json:"data"`
			}
			if json.Unmarshal(body, &payload) == nil && payload.Data != nil {
				out["registered"] = true
				out["remote"] = payload.Data
			}
		}
	}
	return out
}

// SetMarketNodeE2ERequired flips the seller's require-E2E stance
// and pushes it to the platform immediately (registration doubles
// as the update channel); the relay enforces it from the next
// snapshot refresh.
func (a *App) SetMarketNodeE2ERequired(required bool) (map[string]any, error) {
	cfg := a.configSvc.GetMarketNodeConfig()
	cfg.E2ERequired = required
	if err := a.configSvc.SetMarketNodeConfig(cfg); err != nil {
		return nil, err
	}
	if cfg.Enabled && a.authSvc.IsLoggedIn() {
		if _, err := a.registerNodeOnPlatform(cfg.NodeURL, cfg.Transport, cfg.Models, cfg.WireProtocols); err != nil {
			return nil, err
		}
	}
	return a.GetMarketNodeStatus(), nil
}

// DisableMarketNode deregisters the node: stops the heartbeat and clears the local key and configuration.
func (a *App) DisableMarketNode() error {
	if a.authSvc.IsLoggedIn() {
		// A platform-side deregistration failure does not block the local shutdown, avoiding a residual key staying usable.
		_, _, _ = a.authSvc.DoPlatformRequest(http.MethodDelete, "/nodes/me", nil)
	}
	a.stopNodeTunnel()
	_ = keychain.DeleteSecret(marketNodeSecretName)
	_ = keychain.DeleteSecret(marketNodeE2EKeyName)
	gateway.SetNodeSecret("")
	gateway.SetNodeE2EPrivateKey("")
	cfg := a.configSvc.GetMarketNodeConfig()
	cfg.NodeID = ""
	cfg.Enabled = false
	return a.configSvc.SetMarketNodeConfig(cfg)
}

// restoreMarketNode restores the node key at startup and resumes the heartbeat; if the key is missing it attempts to register again.
func (a *App) restoreMarketNode() {
	cfg := a.configSvc.GetMarketNodeConfig()
	if !cfg.Enabled {
		return
	}
	if cfg.Transport != "tunnel" && strings.TrimSpace(cfg.NodeURL) == "" {
		return
	}
	if secret, err := keychain.GetSecret(marketNodeSecretName); err == nil && secret != "" {
		gateway.SetNodeSecret(secret)
		a.ensureNodeE2EKey()
		a.startNodeHeartbeat()
		a.startNodeTunnel()
		return
	}
	go func() {
		if !a.authSvc.IsLoggedIn() {
			return
		}
		if _, err := a.registerNodeOnPlatform(cfg.NodeURL, cfg.Transport, cfg.Models, cfg.WireProtocols); err == nil {
			a.startNodeHeartbeat()
			a.startNodeTunnel()
		}
	}()
}

func (a *App) startNodeHeartbeat() {
	if !atomic.CompareAndSwapInt32(&nodeHeartbeatRunning, 0, 1) {
		return
	}
	go func() {
		defer atomic.StoreInt32(&nodeHeartbeatRunning, 0)
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-ticker.C:
				cfg := a.configSvc.GetMarketNodeConfig()
				if !cfg.Enabled || (cfg.Transport != "tunnel" && strings.TrimSpace(cfg.NodeURL) == "") {
					return
				}
				_, _ = a.registerNodeOnPlatform(cfg.NodeURL, cfg.Transport, cfg.Models, cfg.WireProtocols)
				a.startNodeTunnel()
			}
		}
	}()
}

// ensureNodeE2EKey returns the node's E2E public key, generating
// and persisting the keypair in the system keychain on first use
// and installing the private half into the gateway. A keychain
// failure disables the capability quietly (registration proceeds
// without E2E) rather than breaking node registration itself.
func (a *App) ensureNodeE2EKey() string {
	if pub := gateway.NodeE2EPublicKey(); pub != "" {
		return pub
	}
	if priv, err := keychain.GetSecret(marketNodeE2EKeyName); err == nil && priv != "" {
		gateway.SetNodeE2EPrivateKey(priv)
		if pub := gateway.NodeE2EPublicKey(); pub != "" {
			return pub
		}
	}
	priv, pub, err := gateway.GenerateNodeE2EKeyPair()
	if err != nil {
		return ""
	}
	_ = keychain.SaveSecret(marketNodeE2EKeyName, priv)
	gateway.SetNodeE2EPrivateKey(priv)
	return pub
}

// registerNodeOnPlatform calls the platform registration API and writes the returned shared secret to the keychain and gateway.
func (a *App) registerNodeOnPlatform(nodeURL, transport string, models, protocols []string) (map[string]any, error) {
	if !a.authSvc.IsLoggedIn() {
		return nil, fmt.Errorf("not logged in")
	}
	if transport != "tunnel" {
		transport = "url"
	}
	payloadMap := map[string]any{
		"node_url":       nodeURL,
		"transport":      transport,
		"display_name":   "SeasAGI Client Node",
		"models":         models,
		"wire_protocols": protocols,
	}
	// TM-18: advertise the node's E2E public key and the seller's
	// require-E2E stance on every registration/heartbeat.
	if pub := a.ensureNodeE2EKey(); pub != "" {
		payloadMap["e2e_pubkey"] = pub
		payloadMap["e2e_required"] = a.configSvc.GetMarketNodeConfig().E2ERequired
	}
	payload, err := json.Marshal(payloadMap)
	if err != nil {
		return nil, err
	}
	status, body, err := a.authSvc.DoPlatformRequest(http.MethodPost, "/nodes/register", payload)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
	}
	_ = json.Unmarshal(body, &parsed)
	if status >= 400 {
		return nil, fmt.Errorf("register node failed (%d): %s", status, parsed.Error)
	}
	if parsed.Data == nil {
		return nil, fmt.Errorf("empty node registration response")
	}
	if secret, ok := parsed.Data["node_secret"].(string); ok && secret != "" {
		_ = keychain.SaveSecret(marketNodeSecretName, secret)
		gateway.SetNodeSecret(secret)
	}
	return parsed.Data, nil
}

func (a *App) HandleDeepLink(rawURL string) error {
	return a.deeplinkMgr.Handle(rawURL)
}

func (a *App) Register(email, password, displayName string) error {
	return a.authSvc.Register(email, password, displayName)
}

func (a *App) GetCloudUsage() (map[string]any, error) {
	usageData, err := a.authSvc.FetchCloudUsage()
	if err != nil {
		return nil, err
	}
	if usageData == nil {
		return nil, nil
	}
	return map[string]any{
		"month_requests":      usageData.MonthRequests,
		"month_input_tokens":  usageData.MonthInputTokens,
		"month_output_tokens": usageData.MonthOutputTokens,
		"total_cost_usd":      usageData.TotalCostUSD,
	}, nil
}

func (a *App) GetCloudBilling() (map[string]any, error) {
	billingData, err := a.authSvc.FetchCloudBilling()
	if err != nil {
		return nil, err
	}
	if billingData == nil {
		return nil, nil
	}
	return map[string]any{
		"plan_id":        billingData.PlanID,
		"plan_name":      billingData.PlanName,
		"price":          billingData.Price,
		"quota":          billingData.Quota,
		"used_quota":     billingData.UsedQuota,
		"renewal_date":   billingData.RenewalDate,
		"relay_enabled":  billingData.RelayEnabled,
		"relay_gateways": billingData.RelayGateways,
	}, nil
}

// GetOverageUsage gets the current user's overage usage (the Go backend proxies the platform request, so the frontend never holds and sends out the platform token).
func (a *App) GetOverageUsage() (map[string]any, error) {
	rec, err := a.authSvc.FetchOverageUsage()
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, nil
	}
	return map[string]any{
		"overage_id":       rec.OverageID,
		"user_id":          rec.UserID,
		"plan_id":          rec.PlanID,
		"billing_period":   rec.BillingPeriod,
		"overage_requests": rec.OverageRequests,
		"overage_cost":     rec.OverageCost,
		"currency":         rec.Currency,
		"billed":           rec.Billed,
		"invoice_id":       rec.InvoiceID,
		"created_at":       rec.CreatedAt,
	}, nil
}

// PlatformRequest is the unified proxy entry for the platform API: the Go backend attaches the access token and forwards,
// so the frontend does not need to hold the platform token, nor connect to the platform address directly (avoiding bypassing the Wails layer).
// Returns { status, body }, where status is the platform HTTP status code and body is the parsed response body (falls back to a string when not JSON).
func (a *App) PlatformRequest(method, path, body string) (map[string]any, error) {
	var payload []byte
	if strings.TrimSpace(body) != "" {
		payload = []byte(body)
	}
	status, respBody, err := a.authSvc.DoPlatformRequest(method, path, payload)
	if err != nil {
		return nil, err
	}
	var parsed any
	if len(respBody) > 0 {
		if json.Unmarshal(respBody, &parsed) != nil {
			parsed = string(respBody)
		}
	}
	return map[string]any{
		"status": status,
		"body":   parsed,
	}, nil
}

func (a *App) FetchActiveGrants() ([]map[string]any, error) {
	grants, err := a.authSvc.FetchActiveGrants()
	if err != nil {
		return nil, err
	}
	result := make([]map[string]any, 0, len(grants))
	statuses := make(map[string]string, len(grants))
	for _, g := range grants {
		models := make([]map[string]any, 0, len(g.Models))
		for _, m := range g.Models {
			models = append(models, map[string]any{
				"model_id":            m.ModelID,
				"wire_protocol":       m.WireProtocol,
				"input_price_per_1m":  m.InputPricePer1M,
				"output_price_per_1m": m.OutputPricePer1M,
			})
		}
		result = append(result, map[string]any{
			"grant_id":          g.GrantID,
			"grantor_user_id":   g.GrantorUserID,
			"channel_id":        g.ChannelID,
			"token_fingerprint": g.TokenFingerprint,
			"granted_quota_usd": g.GrantedQuotaUSD,
			"used_quota_usd":    g.UsedQuotaUSD,
			"remaining_quota":   g.RemainingQuota,
			"granted_tokens":    g.GrantedTokens,
			"used_tokens":       g.UsedTokens,
			"remaining_tokens":  g.RemainingTokens,
			"status":            g.Status,
			"expires_at":        g.ExpiresAt,
			"models":            models,
		})
		statuses[g.GrantID] = effectiveGrantStatus(g.Status, g.ExpiresAt)
	}
	// Sync to the routing layer: the grant:// virtual channel shows health based on the real status (R2-2).
	a.configSvc.SetMarketGrantStatuses(statuses)
	return result, nil
}

// effectiveGrantStatus folds "already expired" into expired, for unified judgment by channel health and notifications.
func effectiveGrantStatus(status, expiresAt string) string {
	if exp := strings.TrimSpace(expiresAt); exp != "" {
		if t, err := time.Parse(time.RFC3339, exp); err == nil && time.Now().After(t) {
			return "expired"
		}
	}
	return status
}

// marketRelayURL returns the Token market relay address: the user's selected subscription first, then the relay_gateways delivered by cloud billing.
func (a *App) marketRelayURL() string {
	if u := strings.TrimSpace(a.configSvc.GetSelectedGrantRelayURL()); u != "" {
		return u
	}
	billing, err := a.authSvc.FetchCloudBilling()
	if err != nil || billing == nil {
		return ""
	}
	for _, gw := range billing.RelayGateways {
		if gw.Host != "" && gw.Port > 0 {
			return fmt.Sprintf("http://%s:%d", gw.Host, gw.Port)
		}
	}
	return ""
}

// SetGrantStatusNotifier injects the system notification capability (tray) to remind the user when the subscription status changes (R1-2).
func (a *App) SetGrantStatusNotifier(fn func(title, body string)) {
	a.grantNotifier = fn
}

// StartMarketGrantWatcher periodically refreshes the subscription status: updates routing health and notifies when it goes from "active" to "exhausted/expired".
// It reuses the platform's existing /token-market/grants/active query and introduces no push infrastructure.
func (a *App) StartMarketGrantWatcher(ctx context.Context) {
	if !atomic.CompareAndSwapInt32(&a.grantWatcherRunning, 0, 1) {
		return
	}
	defer atomic.StoreInt32(&a.grantWatcherRunning, 0)

	prev := make(map[string]string)
	refresh := func() {
		if !a.authSvc.IsLoggedIn() {
			return
		}
		grants, err := a.authSvc.FetchActiveGrants()
		if err != nil {
			logging.Debugf("grant watcher: fetch active grants failed: %v", err)
			return
		}
		statuses := make(map[string]string, len(grants))
		for _, g := range grants {
			state := effectiveGrantStatus(g.Status, g.ExpiresAt)
			statuses[g.GrantID] = state
			if prevState, ok := prev[g.GrantID]; ok && prevState == "active" && state != "active" {
				if a.grantNotifier != nil {
					title := "订阅额度已用尽"
					if state == "expired" {
						title = "订阅已到期"
					}
					a.grantNotifier(title, fmt.Sprintf("Grant %s 状态变为 %s，请及时续费以继续使用。", g.GrantID, state))
				}
			}
		}
		// Grants no longer in the active list (revoked/deleted) also need their health updated.
		for grantID := range prev {
			if _, ok := statuses[grantID]; !ok {
				statuses[grantID] = "revoked"
			}
		}
		a.configSvc.SetMarketGrantStatuses(statuses)
		prev = statuses
	}

	refresh()
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			refresh()
		}
	}
}

// SetSelectedGrant selects the global subscription Grant.
//
// P1: only accept a Grant returned by the platform /token-market/grants/active that is active and still has remaining quota,
// avoiding the client saving an expired/someone else's/exhausted ID that only fails at runtime.
func (a *App) SetSelectedGrant(grantID, relayURL string) error {
	grantID = strings.TrimSpace(grantID)
	relayURL = strings.TrimSpace(relayURL)
	if grantID == "" {
		return a.configSvc.SetSelectedGrant("", "")
	}
	if relayURL == "" {
		return fmt.Errorf("token market relay url is required")
	}
	if !a.authSvc.IsLoggedIn() {
		return fmt.Errorf("login required to select a token market grant")
	}
	grants, err := a.authSvc.FetchActiveGrants()
	if err != nil {
		return fmt.Errorf("failed to verify grant: %w", err)
	}
	for _, g := range grants {
		if g.GrantID != grantID {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(g.Status), "active") {
			return fmt.Errorf("grant %s is not active", grantID)
		}
		if g.RemainingQuota <= 0 {
			return fmt.Errorf("grant %s has no remaining quota", grantID)
		}
		return a.configSvc.SetSelectedGrant(grantID, relayURL)
	}
	return fmt.Errorf("grant %s is not in the current user's active grants", grantID)
}

// GetGrantFallbackToBYOK returns whether falling back to the user's own key is allowed after an explicit Grant fails (default false).
func (a *App) GetGrantFallbackToBYOK() bool {
	return a.configSvc.GetGrantFallbackToBYOK()
}

// SetGrantFallbackToBYOK sets whether falling back to the user's own key is allowed after an explicit Grant fails.
func (a *App) SetGrantFallbackToBYOK(enabled bool) error {
	return a.configSvc.SetGrantFallbackToBYOK(enabled)
}

func (a *App) GetSelectedGrant() map[string]any {
	return map[string]any{
		"grant_id":  a.configSvc.GetSelectedGrantID(),
		"relay_url": a.configSvc.GetSelectedGrantRelayURL(),
	}
}

func (a *App) ClearSelectedGrant() error {
	return a.configSvc.SetSelectedGrant("", "")
}

func (a *App) GetPlans() ([]map[string]any, error) {
	if !a.authSvc.IsLoggedIn() {
		return nil, fmt.Errorf("not logged in")
	}
	plans, err := a.authSvc.FetchPlans()
	if err != nil {
		return nil, err
	}
	result := make([]map[string]any, 0, len(plans))
	for _, p := range plans {
		entry := map[string]any{
			"plan_id":            p.PlanID,
			"name":               p.Name,
			"description":        p.Description,
			"price":              p.Price,
			"monthly_quota":      p.MonthlyQuota,
			"max_rpm":            p.MaxRPM,
			"max_tpm":            p.MaxTPM,
			"sort_order":         p.SortOrder,
			"relay_enabled":      p.RelayEnabled,
			"overage_unit_price": p.OverageUnitPrice,
			"hard_limit_quota":   p.HardLimitQuota,
			"waffo_product_id":   p.WaffoProductID,
		}
		result = append(result, entry)
	}
	return result, nil
}

// FetchCloudCombos retrieves user combos from the cloud server.
func (a *App) FetchCloudCombos() ([]map[string]any, error) {
	combos, err := a.authSvc.FetchCloudCombos()
	if err != nil {
		return nil, err
	}
	result := make([]map[string]any, 0, len(combos))
	for _, c := range combos {
		steps := make([]map[string]any, 0, len(c.Steps))
		for _, s := range c.Steps {
			steps = append(steps, map[string]any{
				"channel_id": s.ChannelID,
				"model":      s.Model,
				"step_role":  s.StepRole,
			})
		}
		result = append(result, map[string]any{
			"combo_id":       c.ComboID,
			"scope":          c.Scope,
			"logical_name":   c.LogicalName,
			"display_name":   c.DisplayName,
			"description":    c.Description,
			"tags":           c.Tags,
			"strategy":       c.Strategy,
			"sticky_uses":    c.StickyUses,
			"quick_strategy": c.QuickStrategy,
			"task_profile":   c.TaskProfile,
			"steps":          steps,
			"status":         c.Status,
			"source":         c.Source,
			"version":        c.Version,
			"created_at":     c.CreatedAt,
			"updated_at":     c.UpdatedAt,
		})
	}
	return result, nil
}

// PushCloudCombo creates a user combo on the cloud server.
func (a *App) PushCloudCombo(logicalName, displayName, description, strategy string, stickyUses int, quickStrategy string, taskProfile map[string]any, stepsJSON string) (map[string]any, error) {
	combo, err := a.authSvc.PushCloudCombo(logicalName, displayName, description, strategy, stickyUses, quickStrategy, taskProfile, []byte(stepsJSON))
	if err != nil {
		return nil, err
	}
	if combo == nil {
		return nil, nil
	}
	return map[string]any{
		"combo_id":       combo.ComboID,
		"logical_name":   combo.LogicalName,
		"display_name":   combo.DisplayName,
		"description":    combo.Description,
		"strategy":       combo.Strategy,
		"sticky_uses":    combo.StickyUses,
		"quick_strategy": combo.QuickStrategy,
		"task_profile":   combo.TaskProfile,
		"status":         combo.Status,
		"version":        combo.Version,
	}, nil
}

// UpdateCloudCombo updates a user combo on the cloud server.
func (a *App) UpdateCloudCombo(comboID, displayName, description, strategy string, stickyUses int, status, quickStrategy string, taskProfile map[string]any, stepsJSON string) error {
	return a.authSvc.UpdateCloudCombo(comboID, displayName, description, strategy, stickyUses, status, quickStrategy, taskProfile, []byte(stepsJSON))
}

// DeleteCloudCombo deletes a user combo on the cloud server.
func (a *App) DeleteCloudCombo(comboID string) error {
	return a.authSvc.DeleteCloudCombo(comboID)
}
