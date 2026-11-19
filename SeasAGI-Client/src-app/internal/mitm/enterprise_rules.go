package mitm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
)

// P2-12: MITM routing rules delivered by the enterprise server (read-only, sorted last).
// Same style as FetchTargetsFromEnterprise: GET {ENTERPRISE_API_BASE_URL}/mitm/routing-rules,
// falling back to the local cache when offline. Enterprise rules are kept in memory and
// are not written to the local config.

const mitmRoutingCacheFile = ".mitm-routing-rules-cache.json"

var (
	enterpriseRulesMu sync.RWMutex
	enterpriseRules   []config.MITMRoutingRule
)

// FetchRoutingRulesFromEnterprise fetches the default MITM routing rules from the enterprise
// server and caches them in memory.
func FetchRoutingRulesFromEnterprise(ctx context.Context, bearerToken string) error {
	enterpriseURL := os.Getenv("ENTERPRISE_API_BASE_URL")
	if enterpriseURL == "" {
		return nil // enterprise server not configured
	}

	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, enterpriseURL+"/mitm/routing-rules", nil)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if cached := loadCachedRoutingRules(); cached != nil {
			setEnterpriseRules(cached)
			return nil
		}
		return fmt.Errorf("fetch routing rules: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		if cached := loadCachedRoutingRules(); cached != nil {
			setEnterpriseRules(cached)
			return nil
		}
		return fmt.Errorf("enterprise API returned %d", resp.StatusCode)
	}

	var result struct {
		Data []config.MITMRoutingRule `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}

	// Mark the source as enterprise uniformly, so the UI can display it read-only and the
	// resolver can sort it last.
	for i := range result.Data {
		result.Data[i].Source = config.MITMRuleSourceEnterprise
	}
	saveCachedRoutingRules(result.Data)
	setEnterpriseRules(result.Data)
	return nil
}

// enterpriseRulesRefreshInterval is the periodic refresh interval for enterprise rules (P4-24).
const enterpriseRulesRefreshInterval = 30 * time.Minute

// StartEnterpriseRulesRefresher starts background enterprise rule syncing (P4-24):
// it fetches once immediately at startup, then refreshes every enterpriseRulesRefreshInterval;
// tokenFn provides the current platform token (returns an empty string when not logged in).
// It silently skips when ENTERPRISE_API_BASE_URL is not configured.
func StartEnterpriseRulesRefresher(ctx context.Context, tokenFn func() string) {
	if os.Getenv("ENTERPRISE_API_BASE_URL") == "" {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	refresh := func() {
		token := ""
		if tokenFn != nil {
			token = tokenFn()
		}
		if err := FetchRoutingRulesFromEnterprise(ctx, token); err != nil {
			logging.Debugf("enterprise mitm routing rules refresh failed: %v", err)
		}
	}
	go refresh()
	go func() {
		ticker := time.NewTicker(enterpriseRulesRefreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				refresh()
			}
		}
	}()
}

// EnterpriseRoutingRules returns a copy of the enterprise-delivered rules currently in memory.
func EnterpriseRoutingRules() []config.MITMRoutingRule {
	enterpriseRulesMu.RLock()
	defer enterpriseRulesMu.RUnlock()
	if len(enterpriseRules) == 0 {
		return nil
	}
	out := make([]config.MITMRoutingRule, len(enterpriseRules))
	copy(out, enterpriseRules)
	return out
}

func setEnterpriseRules(rules []config.MITMRoutingRule) {
	enterpriseRulesMu.Lock()
	enterpriseRules = rules
	enterpriseRulesMu.Unlock()
}

func getRoutingCachePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return mitmRoutingCacheFile
	}
	return filepath.Join(home, ".seasagi", mitmRoutingCacheFile)
}

func loadCachedRoutingRules() []config.MITMRoutingRule {
	data, err := os.ReadFile(getRoutingCachePath())
	if err != nil {
		return nil
	}
	var result struct {
		Data []config.MITMRoutingRule `json:"data"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil
	}
	for i := range result.Data {
		result.Data[i].Source = config.MITMRuleSourceEnterprise
	}
	return result.Data
}

func saveCachedRoutingRules(rules []config.MITMRoutingRule) {
	data, err := json.Marshal(struct {
		Data []config.MITMRoutingRule `json:"data"`
	}{Data: rules})
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(getRoutingCachePath()), 0700)
	_ = os.WriteFile(getRoutingCachePath(), data, 0600)
}
