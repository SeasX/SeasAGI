package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/urlguard"
)

// Online price sync (after Octopus internal/price.UpdateLLMPrice): fetch the
// models.dev catalog, keep only first-party text-output models of each
// developer, convert USD per 1M tokens to integer micro-USD and cache the
// snapshot on disk so the last synced prices survive offline restarts.
const (
	// DefaultPricingSyncURL is the public models.dev catalog.
	DefaultPricingSyncURL = "https://models.dev/api.json"
	// DefaultPricingSyncInterval is the automatic refresh period.
	DefaultPricingSyncInterval = 24 * time.Hour
	// DefaultPricingSyncTimeout bounds a single sync request.
	DefaultPricingSyncTimeout = 30 * time.Second

	// PricingSourceModelsDev marks prices that came from the models.dev schema.
	PricingSourceModelsDev = "models.dev"

	pricingCacheFileName = "pricing_cache.json"
	pricingCacheVersion  = 1
	// maxPricingBodyBytes caps the catalog download; models.dev is a few MB.
	maxPricingBodyBytes = 64 << 20
	minPricingSyncEvery = time.Hour
)

// developerFamilies maps a models.dev provider id to the model family prefixes
// that provider develops itself. Cloud platforms also host third-party models;
// only a developer's own families are taken from its section, so e.g. a
// reseller's markup never becomes the canonical price.
//
// GLM is listed twice: "zai" is Zhipu's international platform with USD list
// prices; "zhipuai" (open.bigmodel.cn) bills in CNY, which models.dev converts at a
// floating exchange rate. Providers are read in sorted order and the first id wins,
// so "zai" takes precedence and "zhipuai" only fills models Z.AI does not list.
var developerFamilies = map[string][]string{
	"openai":     {"gpt", "o"},
	"anthropic":  {"claude"},
	"google":     {"gemini", "gemma", "lyria", "veo"},
	"deepseek":   {"deepseek"},
	"xai":        {"grok"},
	"alibaba":    {"qwen", "qvq"},
	"zai":        {"glm"},
	"zhipuai":    {"glm"},
	"minimax":    {"minimax"},
	"moonshotai": {"kimi"},
	"v0":         {"v0"},
	"xiaomi":     {"mimo"},
}

// PricingSyncConfig controls the background price sync.
type PricingSyncConfig struct {
	// Enabled turns automatic (startup + periodic) network sync on. Manual
	// "sync now" is always allowed; the on-disk cache is always used.
	Enabled bool
	// URL overrides the catalog URL (mirror). Empty means DefaultPricingSyncURL.
	URL string
	// Interval is the refresh period; values below one hour are raised to one hour.
	Interval time.Duration
	// Timeout bounds one sync request.
	Timeout time.Duration
}

func (c PricingSyncConfig) normalized() PricingSyncConfig {
	c.URL = strings.TrimSpace(c.URL)
	if c.URL == "" {
		c.URL = DefaultPricingSyncURL
	}
	if c.Interval <= 0 {
		c.Interval = DefaultPricingSyncInterval
	}
	if c.Interval < minPricingSyncEvery {
		c.Interval = minPricingSyncEvery
	}
	if c.Timeout <= 0 {
		c.Timeout = DefaultPricingSyncTimeout
	}
	return c
}

// PricingCache is the on-disk snapshot of the last successful sync.
type PricingCache struct {
	Version       int            `json:"version"`
	Source        string         `json:"source"`
	SourceURL     string         `json:"source_url"`
	LastUpdatedAt time.Time      `json:"last_updated_at"`
	Models        []ModelPricing `json:"models"`
}

// PricingSyncStatus is the sync state shown in the UI.
type PricingSyncStatus struct {
	AutoSyncEnabled bool   `json:"auto_sync_enabled"`
	IntervalHours   int    `json:"interval_hours"`
	Source          string `json:"source"`
	SourceURL       string `json:"source_url"`
	// LastUpdatedAt is the time of the snapshot currently in use (from a live
	// sync or the on-disk cache); empty when no online prices are loaded.
	LastUpdatedAt string `json:"last_updated_at,omitempty"`
	LastAttemptAt string `json:"last_attempt_at,omitempty"`
	LastError     string `json:"last_error,omitempty"`
	NextSyncAt    string `json:"next_sync_at,omitempty"`
	Syncing       bool   `json:"syncing"`

	OnlineModelCount   int `json:"online_model_count"`
	StaticModelCount   int `json:"static_model_count"`
	OverrideModelCount int `json:"override_model_count"`
}

// PricingSyncer keeps the catalog's online layer fresh.
type PricingSyncer struct {
	catalog   *PriceCatalog
	client    *http.Client
	cachePath string

	// syncMu serialises network syncs (manual and scheduled).
	syncMu sync.Mutex

	mu            sync.Mutex
	cfg           PricingSyncConfig
	syncing       bool
	lastAttemptAt time.Time
	lastError     string
	nextSyncAt    time.Time
	onUpdate      []func()
	reschedule    chan struct{}
	started       bool
}

// DefaultPricingCachePath returns ~/.seasagi/pricing_cache.json.
func DefaultPricingCachePath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".seasagi", pricingCacheFileName)
}

// NewPricingSyncer builds a syncer and immediately loads the on-disk cache (if
// any) into the catalog's online layer, without touching the network. A nil
// client gets a default one that honours the environment proxy and the
// project's secure-redirect policy.
func NewPricingSyncer(catalog *PriceCatalog, cachePath string, client *http.Client) *PricingSyncer {
	if catalog == nil {
		catalog = DefaultCatalog
	}
	if client == nil {
		client = &http.Client{
			Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment},
			CheckRedirect: urlguard.SecureRedirect,
		}
	}
	s := &PricingSyncer{
		catalog:    catalog,
		client:     client,
		cachePath:  cachePath,
		cfg:        PricingSyncConfig{}.normalized(),
		reschedule: make(chan struct{}, 1),
	}
	if err := s.loadCache(); err != nil && !errors.Is(err, os.ErrNotExist) {
		logging.Warningf("pricing: ignoring unreadable price cache %s: %v", cachePath, err)
	}
	return s
}

// OnUpdate registers a callback fired after a successful sync (e.g. to rebuild
// derived price tables such as the optimizer's).
func (s *PricingSyncer) OnUpdate(fn func()) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	s.onUpdate = append(s.onUpdate, fn)
	s.mu.Unlock()
}

// SetConfig applies a new config; a running scheduler re-plans immediately.
func (s *PricingSyncer) SetConfig(cfg PricingSyncConfig) {
	s.mu.Lock()
	s.cfg = cfg.normalized()
	s.mu.Unlock()
	select {
	case s.reschedule <- struct{}{}:
	default:
	}
}

// Config returns the effective config.
func (s *PricingSyncer) Config() PricingSyncConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Start runs the scheduler until ctx is done: when automatic sync is enabled
// it syncs once shortly after start (asynchronously) and then every Interval.
// When the on-disk snapshot is still fresh, the startup sync waits for it to
// age out instead of hitting the network on every launch.
func (s *PricingSyncer) Start(ctx context.Context, cfg PricingSyncConfig) {
	s.mu.Lock()
	s.cfg = cfg.normalized()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()
	go s.loop(ctx)
}

func (s *PricingSyncer) loop(ctx context.Context) {
	for {
		cfg := s.Config()
		var timer <-chan time.Time
		var t *time.Timer
		if cfg.Enabled {
			wait := s.untilNextSync(cfg)
			s.setNextSync(time.Now().Add(wait))
			t = time.NewTimer(wait)
			timer = t.C
		} else {
			s.setNextSync(time.Time{})
		}
		select {
		case <-ctx.Done():
			if t != nil {
				t.Stop()
			}
			return
		case <-s.reschedule:
			if t != nil {
				t.Stop()
			}
			continue
		case <-timer:
		}
		if _, err := s.SyncNow(ctx); err != nil && ctx.Err() == nil {
			logging.Warningf("pricing: model price sync failed: %v", err)
		}
	}
}

// untilNextSync is zero when the snapshot is missing or older than the
// interval; otherwise it is the remaining age. A failed attempt backs off for
// min(interval, 1h) so an offline machine does not retry in a tight loop.
func (s *PricingSyncer) untilNextSync(cfg PricingSyncConfig) time.Duration {
	s.catalog.mu.RLock()
	updated := s.catalog.onlineUpdatedAt
	s.catalog.mu.RUnlock()
	s.mu.Lock()
	lastAttempt, lastErr := s.lastAttemptAt, s.lastError
	s.mu.Unlock()

	now := time.Now()
	wait := time.Duration(0)
	if !updated.IsZero() {
		if remaining := updated.Add(cfg.Interval).Sub(now); remaining > 0 {
			wait = remaining
		}
	}
	if lastErr != "" && !lastAttempt.IsZero() {
		backoff := min(cfg.Interval, time.Hour)
		if remaining := lastAttempt.Add(backoff).Sub(now); remaining > wait {
			wait = remaining
		}
	}
	return wait
}

func (s *PricingSyncer) setNextSync(t time.Time) {
	s.mu.Lock()
	s.nextSyncAt = t
	s.mu.Unlock()
}

// SyncNow fetches the catalog, updates the online layer and rewrites the cache.
// On any failure the previous snapshot (memory and disk) is kept unchanged.
func (s *PricingSyncer) SyncNow(ctx context.Context) (PricingSyncStatus, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	cfg := s.Config()
	s.mu.Lock()
	s.syncing = true
	s.lastAttemptAt = time.Now()
	s.mu.Unlock()

	err := s.syncOnce(ctx, cfg)

	s.mu.Lock()
	s.syncing = false
	if err != nil {
		s.lastError = err.Error()
	} else {
		s.lastError = ""
	}
	callbacks := append([]func(){}, s.onUpdate...)
	s.mu.Unlock()

	if err == nil {
		for _, fn := range callbacks {
			fn()
		}
	}
	// Let a running scheduler re-plan from the new snapshot / attempt time.
	select {
	case s.reschedule <- struct{}{}:
	default:
	}
	return s.Status(), err
}

func (s *PricingSyncer) syncOnce(ctx context.Context, cfg PricingSyncConfig) error {
	body, err := s.fetch(ctx, cfg)
	if err != nil {
		return err
	}
	models, err := parseModelsDevPrices(body)
	if err != nil {
		return err
	}
	cache := PricingCache{
		Version:       pricingCacheVersion,
		Source:        PricingSourceModelsDev,
		SourceURL:     cfg.URL,
		LastUpdatedAt: time.Now().UTC().Truncate(time.Second),
		Models:        models,
	}
	if err := s.writeCache(cache); err != nil {
		// The new prices are still valid for this run; only persistence failed.
		logging.Warningf("pricing: could not write price cache: %v", err)
	}
	s.catalog.SetOnline(cache.Models, cache.Source, cache.SourceURL, cache.LastUpdatedAt)
	logging.Infof("pricing: synced %d model prices from %s", len(models), cfg.URL)
	return nil
}

func (s *PricingSyncer) fetch(ctx context.Context, cfg PricingSyncConfig) ([]byte, error) {
	if err := urlguard.ValidateSecureURL(cfg.URL, true); err != nil {
		return nil, fmt.Errorf("price sync url: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "SeasAGI-Client")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch model prices: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch model prices: unexpected status %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPricingBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read model prices: %w", err)
	}
	if len(body) > maxPricingBodyBytes {
		return nil, fmt.Errorf("model price catalog exceeds %d bytes", maxPricingBodyBytes)
	}
	return body, nil
}

// modelsDevCost keeps the price fields as json.Number so the decimal text is
// converted to micro-USD exactly, with no float64 round trip.
type modelsDevCost struct {
	Input      json.Number `json:"input"`
	Output     json.Number `json:"output"`
	CacheRead  json.Number `json:"cache_read"`
	CacheWrite json.Number `json:"cache_write"`
	Reasoning  json.Number `json:"reasoning"`
	InputAudio json.Number `json:"input_audio"`
}

type modelsDevModel struct {
	ID         string `json:"id"`
	Family     string `json:"family"`
	Modalities struct {
		Output []string `json:"output"`
	} `json:"modalities"`
	Cost *modelsDevCost `json:"cost"`
}

type modelsDevProvider struct {
	Models map[string]modelsDevModel `json:"models"`
}

// parseModelsDevPrices extracts first-party, text-output, non-embedding model
// prices from a models.dev api.json document.
func parseModelsDevPrices(body []byte) ([]ModelPricing, error) {
	var providers map[string]json.RawMessage
	if err := json.Unmarshal(body, &providers); err != nil {
		return nil, fmt.Errorf("parse model prices: %w", err)
	}
	byID := make(map[string]ModelPricing)
	// Deterministic provider order so a duplicate id always resolves the same way.
	providerIDs := make([]string, 0, len(developerFamilies))
	for id := range developerFamilies {
		providerIDs = append(providerIDs, id)
	}
	sort.Strings(providerIDs)
	for _, providerID := range providerIDs {
		raw, ok := providers[providerID]
		if !ok {
			continue
		}
		var provider modelsDevProvider
		if err := json.Unmarshal(raw, &provider); err != nil {
			// One malformed provider must not discard the others.
			logging.Warningf("pricing: skipping malformed provider %q: %v", providerID, err)
			continue
		}
		families := developerFamilies[providerID]
		for key, m := range provider.Models {
			id := normalizeModelName(m.ID)
			if id == "" {
				id = normalizeModelName(key)
			}
			family := strings.ToLower(m.Family)
			if id == "" || m.Cost == nil {
				continue
			}
			if !slices.Contains(m.Modalities.Output, "text") ||
				strings.Contains(id, "embed") || strings.Contains(family, "embed") {
				continue
			}
			if !hasFamilyPrefix(family, families) {
				continue
			}
			p, ok := modelsDevToPricing(id, *m.Cost)
			if !ok {
				continue
			}
			if _, dup := byID[id]; !dup {
				byID[id] = p
			}
		}
	}
	if len(byID) == 0 {
		return nil, errors.New("model price catalog contained no usable prices")
	}
	out := make([]ModelPricing, 0, len(byID))
	for _, p := range byID {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Model < out[j].Model })
	return out, nil
}

func hasFamilyPrefix(family string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(family, prefix) {
			return true
		}
	}
	return false
}

// modelsDevToPricing converts a models.dev cost block (USD per 1M tokens) to a
// micro-USD entry. Entries with neither an input nor an output price, or with
// any unparseable field, are rejected rather than billed as free.
func modelsDevToPricing(id string, c modelsDevCost) (ModelPricing, bool) {
	p := ModelPricing{Model: id}
	fields := []struct {
		raw json.Number
		dst *int64
	}{
		{c.Input, &p.InputMicroPer1M},
		{c.Output, &p.OutputMicroPer1M},
		{c.CacheRead, &p.CacheReadMicroPer1M},
		{c.CacheWrite, &p.CacheWrite5mMicroPer1M},
		{c.Reasoning, &p.ReasoningMicroPer1M},
		{c.InputAudio, &p.AudioMicroPer1M},
	}
	for _, f := range fields {
		v, err := usdDecimalToMicro(f.raw)
		if err != nil {
			return ModelPricing{}, false
		}
		*f.dst = v
	}
	if p.InputMicroPer1M == 0 && p.OutputMicroPer1M == 0 {
		return ModelPricing{}, false
	}
	return p, true
}

// usdDecimalToMicro converts a decimal USD string to integer micro-USD exactly
// (round half away from zero). Empty means absent (0); negatives clamp to 0.
func usdDecimalToMicro(n json.Number) (int64, error) {
	s := strings.TrimSpace(n.String())
	if s == "" {
		return 0, nil
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return 0, fmt.Errorf("invalid price %q", s)
	}
	if r.Sign() <= 0 {
		return 0, nil
	}
	r.Mul(r, big.NewRat(MicroPerUSD, 1))
	num, den := r.Num(), r.Denom()
	q, m := new(big.Int).QuoRem(num, den, new(big.Int))
	if new(big.Int).Mul(m, big.NewInt(2)).Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	// Cap far above any real price (1e9 micro = $1000 per 1M tokens is already
	// extreme) to keep cost arithmetic inside int64.
	const maxMicro = 1_000_000_000_000
	if !q.IsInt64() || q.Int64() > maxMicro {
		return 0, fmt.Errorf("price %q out of range", s)
	}
	return q.Int64(), nil
}

func (s *PricingSyncer) loadCache() error {
	if s.cachePath == "" {
		return os.ErrNotExist
	}
	data, err := os.ReadFile(s.cachePath)
	if err != nil {
		return err
	}
	var cache PricingCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return err
	}
	if len(cache.Models) == 0 {
		return errors.New("cache holds no models")
	}
	if cache.Source == "" {
		cache.Source = PricingSourceModelsDev
	}
	s.catalog.SetOnline(cache.Models, cache.Source, cache.SourceURL, cache.LastUpdatedAt)
	return nil
}

// writeCache writes the snapshot atomically with owner-only permissions.
func (s *PricingSyncer) writeCache(cache PricingCache) error {
	if s.cachePath == "" {
		return nil
	}
	dir := filepath.Dir(s.cachePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, pricingCacheFileName+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.cachePath); err != nil {
		return err
	}
	return os.Chmod(s.cachePath, 0o600)
}

// Status reports the current sync state.
func (s *PricingSyncer) Status() PricingSyncStatus {
	s.catalog.mu.RLock()
	source, sourceURL, updated := s.catalog.onlineSource, s.catalog.onlineSourceURL, s.catalog.onlineUpdatedAt
	online, overrides := len(s.catalog.online.entries), len(s.catalog.overrides.entries)
	s.catalog.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	st := PricingSyncStatus{
		AutoSyncEnabled:    s.cfg.Enabled,
		IntervalHours:      int(s.cfg.Interval / time.Hour),
		Source:             source,
		SourceURL:          sourceURL,
		LastError:          s.lastError,
		Syncing:            s.syncing,
		OnlineModelCount:   online,
		StaticModelCount:   StaticModelCount(),
		OverrideModelCount: overrides,
	}
	if st.SourceURL == "" {
		st.SourceURL = s.cfg.URL
	}
	if online > 0 && !updated.IsZero() {
		st.LastUpdatedAt = updated.UTC().Format(time.RFC3339)
	}
	if !s.lastAttemptAt.IsZero() {
		st.LastAttemptAt = s.lastAttemptAt.UTC().Format(time.RFC3339)
	}
	if s.cfg.Enabled && !s.nextSyncAt.IsZero() {
		st.NextSyncAt = s.nextSyncAt.UTC().Format(time.RFC3339)
	}
	return st
}
