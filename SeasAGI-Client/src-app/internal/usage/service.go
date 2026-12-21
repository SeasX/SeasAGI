package usage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
)

// maxRecords caps how many in-memory records are retained; the oldest are
// dropped once the cap is exceeded (and the file is compacted periodically).
const maxRecords = 10000

// usageCompactBytes is the on-disk size limit for the append-only log; once
// exceeded it is compacted immediately.
const usageCompactBytes = 8 << 20

// Fallback pricing (USD per 1M tokens) used when a model is not present in the
// pricing table. The record is flagged via UsageRecord.CostEstimated.
const (
	fallbackInputPricePer1M  = 1.0
	fallbackOutputPricePer1M = 1.0
)

// Cache token price ratios applied to the model's input price. Providers bill
// prompt-cache reads at a steep discount and cache writes at a premium.
const (
	cacheReadPriceRatio  = 0.1
	cacheWritePriceRatio = 1.25
)

type UsageRecord struct {
	Timestamp    string `json:"timestamp"`
	ChannelID    string `json:"channel_id"`
	ChannelName  string `json:"channel_name"`
	Model        string `json:"model"`
	RequestCount int    `json:"request_count"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	// CostMicro is the authoritative cost (integer micro-USD); CostUSD is kept
	// only for display and legacy callers.
	CostMicro int64   `json:"cost_micro"`
	CostUSD   float64 `json:"cost_usd"`
	// CostEstimated is true when the model was not found in the pricing table and
	// a fallback price was applied.
	CostEstimated bool `json:"cost_estimated,omitempty"`
	// BillingSkipped means an unknown model was skipped for billing under the
	// reject policy, with cost recorded as 0.
	BillingSkipped bool `json:"billing_skipped,omitempty"`
	// PricingStatus is the unified pricing verdict for this record: priced,
	// fallback, skipped or unpriced. It is the cross-tier contract shared with the
	// community and enterprise servers (MAG-1).
	PricingStatus string `json:"pricing_status,omitempty"`
	// UnpricedTokens counts tokens whose price could not be resolved; they are
	// billed with a fallback price (or zero under the reject policy) but must
	// never be silently dropped from reconciliation.
	UnpricedTokens int64 `json:"unpriced_tokens,omitempty"`
	// CacheUnknownTokens counts cache read/write tokens billed at a ratio-derived
	// price because the model had no explicit cache price entry.
	CacheUnknownTokens int64 `json:"cache_unknown_tokens,omitempty"`

	// Token v2 breakdown (P0-6)
	CacheReadTokens     int64  `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens    int64  `json:"cache_write_tokens,omitempty"`
	CacheWrite5mTokens  int64  `json:"cache_write_5m_tokens,omitempty"`
	CacheWrite1hTokens  int64  `json:"cache_write_1h_tokens,omitempty"`
	UncachedInputTokens int64  `json:"uncached_input_tokens,omitempty"`
	ReasoningTokens     int64  `json:"reasoning_tokens,omitempty"`
	NonReasoningOutput  int64  `json:"non_reasoning_output,omitempty"`
	UnclassifiedTokens  int64  `json:"unclassified_tokens,omitempty"`
	ImageTokens         int64  `json:"image_tokens,omitempty"`
	AudioTokens         int64  `json:"audio_tokens,omitempty"`
	TokenQuality        string `json:"token_quality,omitempty"` // complete/inconsistent/unclassified

	// Latency metrics (P0-7)
	TTFTMs    int64 `json:"ttft_ms,omitempty"`    // Time To First Token (streaming)
	LatencyMs int64 `json:"latency_ms,omitempty"` // Total request latency

	// Service tier (P0-8)
	ServiceTier string `json:"service_tier,omitempty"` // default/priority/auto

	// Response headers snapshot (P0-9)
	RateLimitRemaining int   `json:"rate_limit_remaining,omitempty"`
	RateLimitLimit     int   `json:"rate_limit_limit,omitempty"`
	RateLimitReset     int64 `json:"rate_limit_reset,omitempty"`

	// ENH-9 T4: agent attribution (X-Agent-Id / X-Session-Id).
	AgentID   string `json:"agent_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`

	// PriceEvidence is the price evidence for this request (P0-2): records the price snapshot actually used,
	// plus the optional shadow price comparison. Shadow prices are only for comparison and do not participate in CostMicro settlement.
	PriceEvidence *PriceEvidence `json:"price_evidence,omitempty"`

	// Local project/cost-center attribution (P0-3); written by request headers or the default config.
	ProjectID  string `json:"project_id,omitempty"`
	CostCenter string `json:"cost_center,omitempty"`

	// Token Market reconciliation attribution (P0): the grant this
	// record consumed (buyer side) or served (seller node side) and the
	// relay's billing request id, so the local record can be matched
	// against the platform ledger row for the same call.
	GrantID        string `json:"grant_id,omitempty"`
	RelayRequestID string `json:"relay_request_id,omitempty"`
	// Attestation is the E2E usage attestation the local node produced
	// for a sealed market call (seller side only); it is attached after
	// the fact via AttachAttestation because it is computed once the
	// local chain has finished serving the call.
	Attestation string `json:"attestation,omitempty"`
}

// PriceEvidence is the auditable price snapshot of a single request.
// All amounts are in micro-USD; the Price unit is micro-USD / 1M tokens.
type PriceEvidence struct {
	Model     string       `json:"model"`
	Source    string       `json:"source"`  // priced | fallback | skipped
	Version   string       `json:"version"` // catalog version + price fingerprint, for reproducibility
	Currency  string       `json:"currency"`
	Unit      string       `json:"unit"` // micro_usd_per_1m
	Price     ModelPricing `json:"price"`
	CostMicro int64        `json:"cost_micro"`

	// Layer is the catalog layer the price came from: override (user edit),
	// online (synced models.dev snapshot) or static (built-in master table).
	// Empty for fallback/skipped records.
	Layer string `json:"layer,omitempty"`
	// CatalogVersion identifies the online snapshot, e.g.
	// "models.dev@2026-12-10T08:00:00Z"; set only when Layer is online.
	CatalogVersion string `json:"catalog_version,omitempty"`

	// Shadow price: comparison only, does not affect CostMicro.
	ShadowPrice      *ModelPricing `json:"shadow_price,omitempty"`
	ShadowCostMicro  *int64        `json:"shadow_cost_micro,omitempty"`
	ShadowDeltaMicro *int64        `json:"shadow_delta_micro,omitempty"`
}

// pricingCatalogVersion identifies the version of the client's built-in price catalog; the price entries themselves also have a fingerprint.
const pricingCatalogVersion = "client-pricing-v1"

// pricingFingerprint returns "catalog version + price entry hash", used to reproduce the billing basis of a given run.
func pricingFingerprint(p ModelPricing) string {
	raw, err := json.Marshal(p)
	if err != nil {
		return pricingCatalogVersion
	}
	sum := sha256.Sum256(raw)
	return pricingCatalogVersion + ":" + hex.EncodeToString(sum[:6])
}

type DailyUsage struct {
	Date              string                   `json:"date"`
	TotalRequests     int                      `json:"total_requests"`
	TotalInputTokens  int64                    `json:"total_input_tokens"`
	TotalOutputTokens int64                    `json:"total_output_tokens"`
	TotalCostMicro    int64                    `json:"total_cost_micro"`
	TotalCostUSD      float64                  `json:"total_cost_usd"`
	ByChannel         map[string]*ChannelUsage `json:"by_channel"`
}

type ChannelUsage struct {
	Requests     int     `json:"requests"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CostMicro    int64   `json:"cost_micro"`
	CostUSD      float64 `json:"cost_usd"`
}

// Pricing status values used by UsageRecord.PricingStatus. These are the
// cross-tier contract names; servers MUST map unknown inputs to Unpriced rather
// than treating them as priced.
const (
	PricingStatusPriced   = "priced"   // matched a real price entry
	PricingStatusFallback = "fallback" // unknown model billed with a fallback price
	PricingStatusSkipped  = "skipped"  // unknown model rejected; cost recorded as 0
	PricingStatusUnpriced = "unpriced" // price unresolved and no fallback applied
	PricingStatusFree     = "free"     // served by a free channel; cost is 0 by definition (R2-11)
)

type UnknownModelPolicy string

const (
	// UnknownModelFallback bills with the fallback price and flags CostEstimated;
	// this is the default policy.
	UnknownModelFallback UnknownModelPolicy = "fallback"
	// UnknownModelReject rejects billing: the record is still created, but cost is
	// 0 and BillingSkipped is set.
	UnknownModelReject UnknownModelPolicy = "reject"
)

type Service struct {
	mu      sync.RWMutex
	records []UsageRecord
	// pricing is the user's persisted price table. Rows identical to the static
	// master table are not treated as overrides (see refreshOverridesLocked).
	pricing []ModelPricing
	// pricingEdited is true once the user saved the table (SavePricing). Until
	// then the table is only a seeded copy of the static defaults: it is
	// re-seeded on start-up and never treated as an override.
	pricingEdited bool
	// overrides indexes the rows of pricing the user actually changed; they
	// take precedence over online and static prices.
	overrides priceIndex
	// catalog supplies the online layer and receives the override layer; nil
	// (tests) means overrides + static only.
	catalog *PriceCatalog
	// shadowPricing is the shadow price list (P0-2): participates only in comparison, not settlement.
	shadowPricing []ModelPricing
	policy        UnknownModelPolicy
	path          string
	// warnedUnknown records unknown models already warned about, to avoid
	// repeating the log line on every request.
	warnedUnknown map[string]struct{}
	// appended / appendedBytes track the number of entries and bytes appended
	// since the last full compaction, keeping the disk footprint of the
	// "append log + periodic compaction" scheme bounded.
	appended      int
	appendedBytes int64
}

func NewService() *Service {
	homeDir, _ := os.UserHomeDir()
	path := filepath.Join(homeDir, ".seasagi", "usage_records.json")
	svc := &Service{
		records: make([]UsageRecord, 0),
		pricing: make([]ModelPricing, 0),
		policy:  UnknownModelFallback,
		path:    path,
		catalog: DefaultCatalog,
	}
	svc.load()
	svc.initDefaultPricing()
	return svc
}

// persistLine is one line of the append-only usage log. Exactly one of the
// fields is set per line (PricingUserEdited travels with Pricing).
type persistLine struct {
	Record  *UsageRecord   `json:"record,omitempty"`
	Pricing []ModelPricing `json:"pricing,omitempty"`
	// PricingUserEdited marks Pricing as saved by the user rather than seeded
	// from the built-in defaults; only edited tables yield price overrides.
	PricingUserEdited bool           `json:"pricing_user_edited,omitempty"`
	ShadowPricing     []ModelPricing `json:"shadow_pricing,omitempty"`
	Policy            string         `json:"unknown_model_policy,omitempty"`
}

// load reads the usage log. New files are JSONL (one persistLine per line); a
// legacy single-JSON snapshot ({records:[...],pricing:[...]}) is still accepted
// for backward compatibility.
func (s *Service) load() {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	// Usage records are treated as private data; tighten permissions on the
	// existing file at startup.
	_ = os.Chmod(s.path, 0o600)
	if len(data) == 0 {
		return
	}
	if records, pricing, pricingEdited, shadowPricing, policy, ok := parseJSONL(data); ok {
		s.records = records
		if len(pricing) > 0 {
			s.pricing = pricing
			s.pricingEdited = pricingEdited
		}
		s.shadowPricing = shadowPricing
		if policy != "" {
			s.policy = UnknownModelPolicy(policy)
		}
		return
	}
	// Legacy snapshot fallback.
	var loaded struct {
		Records []UsageRecord  `json:"records"`
		Pricing []ModelPricing `json:"pricing"`
	}
	if err := json.Unmarshal(data, &loaded); err != nil {
		return
	}
	s.records = loaded.Records
	for i := range s.records {
		s.records[i] = normalizeRecordCost(s.records[i])
	}
	s.pricing = loaded.Pricing
}

// parseJSONL decodes the whole file as JSONL. It returns ok=false (without side
// effects) as soon as any line is not a standalone JSON object, which signals a
// legacy pretty-printed snapshot.
func parseJSONL(data []byte) ([]UsageRecord, []ModelPricing, bool, []ModelPricing, string, bool) {
	records := make([]UsageRecord, 0)
	var pricing []ModelPricing
	pricingEdited := false
	var shadowPricing []ModelPricing
	policy := ""
	sawLine := false
	for _, raw := range bytes.Split(data, []byte("\n")) {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 {
			continue
		}
		var pl persistLine
		if err := json.Unmarshal(line, &pl); err != nil {
			return nil, nil, false, nil, "", false
		}
		sawLine = true
		if pl.Record != nil {
			records = append(records, normalizeRecordCost(*pl.Record))
		}
		if len(pl.Pricing) > 0 {
			pricing = pl.Pricing
			pricingEdited = pl.PricingUserEdited
		}
		if len(pl.ShadowPricing) > 0 {
			shadowPricing = pl.ShadowPricing
		}
		if pl.Policy != "" {
			policy = pl.Policy
		}
	}
	return records, pricing, pricingEdited, shadowPricing, policy, sawLine
}

// normalizeRecordCost backfills CostMicro for legacy records: old files only
// stored CostUSD, so it is reverse-derived into micro units at load time,
// ensuring later aggregation no longer depends on float64.
func normalizeRecordCost(r UsageRecord) UsageRecord {
	if r.CostMicro == 0 && r.CostUSD != 0 {
		r.CostMicro = USDToMicro(r.CostUSD)
	}
	if r.CostUSD == 0 && r.CostMicro != 0 {
		r.CostUSD = MicroToUSD(r.CostMicro)
	}
	return r
}

// appendRecordLocked incrementally appends a single record to the log. The
// caller must hold s.mu.
func (s *Service) appendRecordLocked(record UsageRecord) {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		logging.Warningf("usage: create dir for %s failed: %v", s.path, err)
		return
	}
	line, err := json.Marshal(persistLine{Record: &record})
	if err != nil {
		logging.Warningf("usage: marshal record failed: %v", err)
		return
	}
	f, err := os.OpenFile(s.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		logging.Warningf("usage: open %s for append failed: %v", s.path, err)
		return
	}
	defer f.Close()
	// The existing log may have been written with 0644 by an older version;
	// explicitly tighten permissions.
	_ = os.Chmod(s.path, 0o600)
	if _, err := f.Write(append(line, '\n')); err != nil {
		logging.Warningf("usage: append record to %s failed: %v", s.path, err)
		return
	}
	s.appended++
	s.appendedBytes += int64(len(line) + 1)
}

// persist rewrites the whole log atomically (tmp file + rename). Used on
// initialisation, pricing changes, purge and compaction.
func (s *Service) persist() {
	var buf bytes.Buffer
	writeLine := func(pl persistLine) {
		line, err := json.Marshal(pl)
		if err != nil {
			logging.Warningf("usage: marshal persist line failed: %v", err)
			return
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	writeLine(persistLine{Pricing: s.pricing, PricingUserEdited: s.pricingEdited})
	if len(s.shadowPricing) > 0 {
		writeLine(persistLine{ShadowPricing: s.shadowPricing})
	}
	if s.policy != "" && s.policy != UnknownModelFallback {
		writeLine(persistLine{Policy: string(s.policy)})
	}
	for i := range s.records {
		writeLine(persistLine{Record: &s.records[i]})
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		logging.Warningf("usage: create dir for %s failed: %v", s.path, err)
		return
	}
	tmpFile := s.path + ".tmp"
	if err := os.WriteFile(tmpFile, buf.Bytes(), 0o600); err != nil {
		logging.Warningf("usage: write temp file %s failed: %v", tmpFile, err)
		return
	}
	_ = os.Chmod(tmpFile, 0o600)
	if err := os.Rename(tmpFile, s.path); err != nil {
		logging.Warningf("usage: rename %s -> %s failed: %v", tmpFile, s.path, err)
		return
	}
	_ = os.Chmod(s.path, 0o600)
	s.appended = 0
	s.appendedBytes = 0
}

func (s *Service) GetUsageSummary() UsageSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()

	summary := UsageSummary{}
	now := time.Now()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)

	for _, r := range s.records {
		recordTime, _ := time.Parse(time.RFC3339, r.Timestamp)
		if recordTime.After(monthStart) {
			summary.MonthRequests += r.RequestCount
			summary.MonthInputTokens += r.InputTokens
			summary.MonthOutputTokens += r.OutputTokens
			summary.MonthCostMicro += r.CostMicro
			summary.MonthCostUSD += r.CostUSD
		}
	}
	return summary
}

// ProjectUsage is local usage aggregated by project/cost center (P0-3).
type ProjectUsage struct {
	ProjectID    string  `json:"project_id"`
	CostCenter   string  `json:"cost_center"`
	Requests     int     `json:"requests"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CostMicro    int64   `json:"cost_micro"`
	CostUSD      float64 `json:"cost_usd"`
}

// GetProjectUsage aggregates the current calendar month's project/cost-center usage in cost-descending order; unattributed records keep an empty key.
func (s *Service) GetProjectUsage() []ProjectUsage {
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	type key struct{ project, costCenter string }
	agg := make(map[key]*ProjectUsage)
	for _, r := range s.records {
		recordTime, _ := time.Parse(time.RFC3339, r.Timestamp)
		if !recordTime.After(monthStart) {
			continue
		}
		k := key{r.ProjectID, r.CostCenter}
		entry, ok := agg[k]
		if !ok {
			entry = &ProjectUsage{ProjectID: r.ProjectID, CostCenter: r.CostCenter}
			agg[k] = entry
		}
		entry.Requests += r.RequestCount
		entry.InputTokens += r.InputTokens
		entry.OutputTokens += r.OutputTokens
		entry.CostMicro += r.CostMicro
	}
	out := make([]ProjectUsage, 0, len(agg))
	for _, entry := range agg {
		entry.CostUSD = MicroToUSD(entry.CostMicro)
		out = append(out, *entry)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CostMicro != out[j].CostMicro {
			return out[i].CostMicro > out[j].CostMicro
		}
		return out[i].ProjectID < out[j].ProjectID
	})
	return out
}

func (s *Service) GetAllRecords() []UsageRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]UsageRecord, len(s.records))
	copy(result, s.records)
	return result
}

type UsageSummary struct {
	MonthRequests     int     `json:"month_requests"`
	MonthInputTokens  int64   `json:"month_input_tokens"`
	MonthOutputTokens int64   `json:"month_output_tokens"`
	MonthCostMicro    int64   `json:"month_cost_micro"`
	MonthCostUSD      float64 `json:"month_cost_usd"`
}

// AgentUsage is usage aggregated per agent (ENH-9 T4).
type AgentUsage struct {
	AgentID      string  `json:"agent_id"`
	SessionID    string  `json:"session_id"`
	Requests     int     `json:"requests"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CostMicro    int64   `json:"cost_micro"`
	CostUSD      float64 `json:"cost_usd"`
}

// GetAgentUsage aggregates usage by agent_id (optionally further by session_id),
// for "billing by agent".
func (s *Service) GetAgentUsage() []AgentUsage {
	s.mu.RLock()
	defer s.mu.RUnlock()

	type key struct{ agent, session string }
	agg := make(map[key]*AgentUsage)
	for _, r := range s.records {
		if r.AgentID == "" {
			continue
		}
		k := key{r.AgentID, r.SessionID}
		entry, ok := agg[k]
		if !ok {
			entry = &AgentUsage{AgentID: r.AgentID, SessionID: r.SessionID}
			agg[k] = entry
		}
		entry.Requests += r.RequestCount
		entry.InputTokens += r.InputTokens
		entry.OutputTokens += r.OutputTokens
		entry.CostMicro += r.CostMicro
	}
	out := make([]AgentUsage, 0, len(agg))
	for _, entry := range agg {
		entry.CostUSD = MicroToUSD(entry.CostMicro)
		out = append(out, *entry)
	}
	return out
}

// defaultPricing lives in pricing_data.go, generated from the project-wide
// master price file pricing/model-prices.yaml. Do not add price rows by hand:
// edit the master file and run `cd pricing && go run ./gen-pricing all`.

// lookupPricingLocked resolves a model through the three price layers:
// user override → synced online catalog → static master table.
func (s *Service) lookupPricingLocked(model string) (ModelPricing, PriceLayer, bool) {
	online := priceIndex{layer: PriceLayerOnline}
	if s.catalog != nil {
		online = s.catalog.onlineIndex()
	}
	return resolveCatalog(model, s.overrides, online, staticPriceIndex())
}

// refreshOverridesLocked recomputes the override layer from the persisted
// table. Only a table the user saved yields overrides, and within it a row
// counts only when the model is absent from the static table or its price
// differs from the static row, so unchanged copies of the defaults never
// shadow fresher online prices.
func (s *Service) refreshOverridesLocked() {
	if !s.pricingEdited {
		s.overrides = buildPriceIndex(PriceLayerOverride, nil)
		if s.catalog != nil {
			s.catalog.SetOverrides(nil)
		}
		return
	}
	static := make(map[string]ModelPricing, len(defaultPricing))
	for _, p := range defaultPricing {
		static[normalizeModelName(p.Model)] = p
	}
	overrides := make([]ModelPricing, 0)
	for _, p := range s.pricing {
		if def, ok := static[normalizeModelName(p.Model)]; ok && samePrice(def, p) {
			continue
		}
		overrides = append(overrides, p)
	}
	s.overrides = buildPriceIndex(PriceLayerOverride, overrides)
	if s.catalog != nil {
		s.catalog.SetOverrides(overrides)
	}
}

// AllPricing returns a copy of the built-in pricing catalog.
func AllPricing() []ModelPricing {
	out := make([]ModelPricing, len(defaultPricing))
	copy(out, defaultPricing)
	return out
}

// initDefaultPricing seeds the persisted table from the static defaults. A
// table the user never saved is re-seeded, so installs that persisted an older
// generation of the defaults pick up the current master table.
func (s *Service) initDefaultPricing() {
	defer s.refreshOverridesLocked()
	if s.pricingEdited && len(s.pricing) > 0 {
		return
	}
	if slices.Equal(s.pricing, defaultPricing) {
		return
	}
	s.pricing = append([]ModelPricing(nil), defaultPricing...)
	s.pricingEdited = false
	s.persist()
}

func (s *Service) RecordUsage(channelID, channelName, model string, inputTokens, outputTokens int64) {
	s.RecordUsageV2(UsageDetail{
		ChannelID:    channelID,
		ChannelName:  channelName,
		Model:        model,
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
	})
}

// SetShadowPricing sets the shadow price list: comparison only, does not participate in settlement; an empty list disables it.
func (s *Service) SetShadowPricing(pricing []ModelPricing) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shadowPricing = append([]ModelPricing(nil), pricing...)
	s.persist()
}

// GetShadowPricing returns a copy of the current shadow price list.
func (s *Service) GetShadowPricing() []ModelPricing {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]ModelPricing(nil), s.shadowPricing...)
}

func (s *Service) lookupShadowPricingLocked(model string) (ModelPricing, bool) {
	if len(s.shadowPricing) == 0 {
		return ModelPricing{}, false
	}
	return lookupIn(s.shadowPricing, model)
}

// UsageDetail carries the full v2 token breakdown and metrics for a single request.
type UsageDetail struct {
	ChannelID   string
	ChannelName string
	// FreeChannel marks traffic served by a Token-market free
	// channel: the record keeps its tokens but costs 0 (R2-11).
	FreeChannel bool
	Model       string

	// Token Market reconciliation attribution (P0): grant + relay
	// billing request id for market calls; empty for local traffic.
	GrantID        string
	RelayRequestID string
	InputTokens    int64
	OutputTokens   int64

	// Token v2 breakdown
	CacheReadTokens     int64
	CacheWriteTokens    int64
	CacheWrite5mTokens  int64
	CacheWrite1hTokens  int64
	UncachedInputTokens int64
	ReasoningTokens     int64
	NonReasoningOutput  int64
	UnclassifiedTokens  int64
	ImageTokens         int64
	AudioTokens         int64

	// Latency
	TTFTMs    int64
	LatencyMs int64

	// Service tier
	ServiceTier string

	// Response headers
	RateLimitRemaining int
	RateLimitLimit     int
	RateLimitReset     int64

	// ENH-9 T4: agent attribution
	AgentID   string
	SessionID string

	// P0-3 local project/cost-center attribution
	ProjectID  string
	CostCenter string
}

// RecordUsageV2 records a request with full token v2 breakdown, TTFT, service tier,
// and response header snapshot. It returns the USD cost of this record, used for
// deducting per-key quotas.
func (s *Service) RecordUsageV2(detail UsageDetail) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	pricing, layer, found := s.lookupPricingLocked(detail.Model)
	estimated := !found
	billingSkipped := false
	pricingStatus := PricingStatusPriced
	if !found {
		if s.effectivePolicy() == UnknownModelReject {
			// Reject policy: do not fabricate a price for an unknown model; record
			// zero cost and flag it on the record.
			billingSkipped = true
			pricingStatus = PricingStatusSkipped
			s.warnUnknownOnce(detail.Model, "rejected for billing")
		} else {
			pricing = fallbackPricing(detail.Model)
			pricingStatus = PricingStatusFallback
			s.warnUnknownOnce(detail.Model, "billed with fallback price")
		}
	}

	costMicro := estimateCostMicro(detail, pricing)
	if billingSkipped {
		costMicro = 0
	}
	if detail.FreeChannel {
		// R2-11 (2026-12-18): free channels are free in the local
		// ledger too. Routing already treated them as zero-cost, but
		// RecordUsageV2 priced them by model, so free traffic showed
		// a phantom local cost and could trip the monthly cost hard
		// limit and per-key quota deductions. Tokens still record.
		costMicro = 0
		pricingStatus = PricingStatusFree
	}

	// P0-2 price evidence: record the price snapshot actually used this time; shadow prices only compare and do not affect settlement.
	evidence := &PriceEvidence{
		Model:     detail.Model,
		Source:    pricingStatus,
		Version:   pricingFingerprint(pricing),
		Currency:  "USD",
		Unit:      "micro_usd_per_1m",
		Price:     pricing,
		CostMicro: costMicro,
	}
	if found {
		evidence.Layer = string(layer)
		if layer == PriceLayerOnline && s.catalog != nil {
			evidence.CatalogVersion = s.catalog.onlineVersion()
		}
	}
	if shadow, ok := s.lookupShadowPricingLocked(detail.Model); ok {
		shadowCost := estimateCostMicro(detail, shadow)
		if billingSkipped {
			shadowCost = 0
		}
		delta := shadowCost - costMicro
		evidence.ShadowPrice = &shadow
		evidence.ShadowCostMicro = &shadowCost
		evidence.ShadowDeltaMicro = &delta
	}

	// Determine token quality (P0-10)
	quality := classifyTokenQuality(detail)

	inputTokens := detail.InputTokens
	outputTokens := detail.OutputTokens
	if inputTotal := detail.UncachedInputTokens + detail.CacheReadTokens + detail.CacheWriteTokens; inputTotal > 0 {
		inputTokens = inputTotal
	}
	if outputTotal := detail.NonReasoningOutput + detail.ReasoningTokens; outputTotal > 0 {
		outputTokens = outputTotal
	}

	// Unpriced tokens are those billed without a resolved price. They remain in
	// the record so reconciliation can re-price them later (MAG-1).
	unpricedTokens := int64(0)
	if pricingStatus != PricingStatusPriced && pricingStatus != PricingStatusFree {
		unpricedTokens = inputTokens + outputTokens + detail.UnclassifiedTokens
	}
	cacheUnknown := countCacheUnknownTokens(detail, pricing)

	record := UsageRecord{
		Timestamp:           time.Now().Format(time.RFC3339),
		ChannelID:           detail.ChannelID,
		ChannelName:         detail.ChannelName,
		Model:               detail.Model,
		RequestCount:        1,
		InputTokens:         inputTokens,
		OutputTokens:        outputTokens,
		CostMicro:           costMicro,
		CostUSD:             MicroToUSD(costMicro),
		CostEstimated:       estimated,
		BillingSkipped:      billingSkipped,
		PricingStatus:       pricingStatus,
		UnpricedTokens:      unpricedTokens,
		CacheUnknownTokens:  cacheUnknown,
		CacheReadTokens:     detail.CacheReadTokens,
		CacheWriteTokens:    detail.CacheWriteTokens,
		CacheWrite5mTokens:  detail.CacheWrite5mTokens,
		CacheWrite1hTokens:  detail.CacheWrite1hTokens,
		UncachedInputTokens: detail.UncachedInputTokens,
		ReasoningTokens:     detail.ReasoningTokens,
		NonReasoningOutput:  detail.NonReasoningOutput,
		UnclassifiedTokens:  detail.UnclassifiedTokens,
		ImageTokens:         detail.ImageTokens,
		AudioTokens:         detail.AudioTokens,
		TokenQuality:        quality,
		TTFTMs:              detail.TTFTMs,
		LatencyMs:           detail.LatencyMs,
		ServiceTier:         detail.ServiceTier,
		RateLimitRemaining:  detail.RateLimitRemaining,
		RateLimitLimit:      detail.RateLimitLimit,
		RateLimitReset:      detail.RateLimitReset,
		AgentID:             detail.AgentID,
		SessionID:           detail.SessionID,
		PriceEvidence:       evidence,
		ProjectID:           detail.ProjectID,
		CostCenter:          detail.CostCenter,
		GrantID:             detail.GrantID,
		RelayRequestID:      detail.RelayRequestID,
	}

	s.records = append(s.records, record)
	if len(s.records) > maxRecords {
		// Keep only the most recent maxRecords in memory; the file is trimmed
		// together on the next compaction.
		s.records = s.records[len(s.records)-maxRecords:]
	}
	// Incremental append: write a single line per request, avoiding an O(n) full
	// rewrite on every request.
	s.appendRecordLocked(record)
	// Once the threshold is reached, run an atomic compaction to trim the number
	// of on-disk entries back to maxRecords.
	if s.appended >= maxRecords || s.appendedBytes >= usageCompactBytes {
		s.persist()
	}
	return record.CostUSD
}

// effectivePolicy normalizes the zero value to the default fallback policy.
func (s *Service) effectivePolicy() UnknownModelPolicy {
	if s.policy == UnknownModelReject {
		return UnknownModelReject
	}
	return UnknownModelFallback
}

// fallbackPricing builds a fallback price entry for an unknown model, keeping
// the record auditable.
func fallbackPricing(model string) ModelPricing {
	return ModelPricing{
		Model:            model,
		InputMicroPer1M:  USDToMicro(fallbackInputPricePer1M),
		OutputMicroPer1M: USDToMicro(fallbackOutputPricePer1M),
	}
}

// warnUnknownOnce warns only once per unknown model; the caller must hold s.mu.
func (s *Service) warnUnknownOnce(model, reason string) {
	if s.warnedUnknown == nil {
		s.warnedUnknown = make(map[string]struct{})
	}
	if _, ok := s.warnedUnknown[model]; ok {
		return
	}
	s.warnedUnknown[model] = struct{}{}
	logging.Warningf("usage: unknown model %q %s", model, reason)
}

// UnknownModelPolicy returns the current unknown-model billing policy.
func (s *Service) UnknownModelPolicy() UnknownModelPolicy {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.effectivePolicy()
}

// SetUnknownModelPolicy sets and persists the unknown-model billing policy; an
// invalid value returns an error and makes no change.
func (s *Service) SetUnknownModelPolicy(policy UnknownModelPolicy) error {
	if policy != UnknownModelFallback && policy != UnknownModelReject {
		return fmt.Errorf("invalid unknown model policy %q", policy)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.policy = policy
	s.persist()
	return nil
}

func (s *Service) GetDailyUsage(days int) []DailyUsage {
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now()
	result := make([]DailyUsage, 0, days)

	for i := days - 1; i >= 0; i-- {
		date := now.AddDate(0, 0, -i).Format("2006-01-02")
		daily := DailyUsage{
			Date:      date,
			ByChannel: make(map[string]*ChannelUsage),
		}

		for _, r := range s.records {
			if len(r.Timestamp) >= 10 && r.Timestamp[:10] == date {
				daily.TotalRequests += r.RequestCount
				daily.TotalInputTokens += r.InputTokens
				daily.TotalOutputTokens += r.OutputTokens
				daily.TotalCostMicro += r.CostMicro
				daily.TotalCostUSD += r.CostUSD

				ch, ok := daily.ByChannel[r.ChannelID]
				if !ok {
					ch = &ChannelUsage{}
					daily.ByChannel[r.ChannelID] = ch
				}
				ch.Requests += r.RequestCount
				ch.InputTokens += r.InputTokens
				ch.OutputTokens += r.OutputTokens
				ch.CostMicro += r.CostMicro
				ch.CostUSD += r.CostUSD
			}
		}
		result = append(result, daily)
	}

	return result
}

// HourlyUsage is a single hourly bucket (UTC) of aggregated usage, used by the
// adaptive timeline. Storage is always UTC; callers may format for the tenant's
// local timezone.
type HourlyUsage struct {
	Hour              string  `json:"hour"`
	TotalRequests     int     `json:"total_requests"`
	TotalInputTokens  int64   `json:"total_input_tokens"`
	TotalOutputTokens int64   `json:"total_output_tokens"`
	TotalCostMicro    int64   `json:"total_cost_micro"`
	TotalCostUSD      float64 `json:"total_cost_usd"`
}

// GetHourlyUsage returns the last `hours` hourly buckets (UTC), oldest first,
// including empty buckets so timelines stay continuous.
func (s *Service) GetHourlyUsage(hours int) []HourlyUsage {
	if hours <= 0 {
		hours = 24
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now().UTC()
	end := now.Truncate(time.Hour)
	result := make([]HourlyUsage, hours)
	index := make(map[string]int, hours)
	for i := 0; i < hours; i++ {
		hour := end.Add(time.Duration(i-hours+1) * time.Hour)
		key := hour.Format(time.RFC3339)
		result[i] = HourlyUsage{Hour: key}
		index[key] = i
	}

	for _, r := range s.records {
		ts, err := time.Parse(time.RFC3339, r.Timestamp)
		if err != nil {
			continue
		}
		key := ts.UTC().Truncate(time.Hour).Format(time.RFC3339)
		i, ok := index[key]
		if !ok {
			continue
		}
		result[i].TotalRequests += r.RequestCount
		result[i].TotalInputTokens += r.InputTokens
		result[i].TotalOutputTokens += r.OutputTokens
		result[i].TotalCostMicro += r.CostMicro
		result[i].TotalCostUSD += r.CostUSD
	}
	return result
}

// countCacheUnknownTokens returns the cache tokens that will be priced with a
// ratio-derived fallback because the model has no explicit cache price entry.
func countCacheUnknownTokens(d UsageDetail, p ModelPricing) int64 {
	var n int64
	if d.CacheReadTokens > 0 && p.CacheReadMicroPer1M == 0 {
		n += d.CacheReadTokens
	}
	if d.CacheWriteTokens > 0 && p.CacheWrite5mMicroPer1M == 0 && p.CacheWrite1hMicroPer1M == 0 {
		n += d.CacheWriteTokens
	}
	return n
}

func (s *Service) GetTotalUsage() map[string]interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var totalRequests int
	var totalInputTokens int64
	var totalOutputTokens int64
	var totalCostMicro int64
	var totalCostUSD float64

	for _, r := range s.records {
		totalRequests += r.RequestCount
		totalInputTokens += r.InputTokens
		totalOutputTokens += r.OutputTokens
		totalCostMicro += r.CostMicro
		totalCostUSD += r.CostUSD
	}

	return map[string]interface{}{
		"total_requests":      totalRequests,
		"total_input_tokens":  totalInputTokens,
		"total_output_tokens": totalOutputTokens,
		"total_cost_micro":    totalCostMicro,
		"total_cost_usd":      totalCostUSD,
		"record_count":        len(s.records),
	}
}

func (s *Service) ListPricing() []ModelPricing {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]ModelPricing, len(s.pricing))
	copy(result, s.pricing)
	return result
}

func (s *Service) SavePricing(pricing []ModelPricing) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pricing = pricing
	s.pricingEdited = true
	s.refreshOverridesLocked()
	s.persist()
	return nil
}

func (s *Service) PurgeBefore(daysAgo int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().AddDate(0, 0, -daysAgo).Format(time.RFC3339)
	original := len(s.records)
	filtered := make([]UsageRecord, 0, original)
	for _, r := range s.records {
		if r.Timestamp >= cutoff {
			filtered = append(filtered, r)
		}
	}
	s.records = filtered
	sort.Slice(s.records, func(i, j int) bool {
		return s.records[i].Timestamp < s.records[j].Timestamp
	})
	s.persist()
	return original - len(s.records)
}

type ModelStatsEntry struct {
	Model         string  `json:"model"`
	TotalRequests int     `json:"total_requests"`
	TotalErrors   int     `json:"total_errors"`
	AvgLatencyMs  float64 `json:"avg_latency_ms"`
	ErrorRate     float64 `json:"error_rate"`
}

func (s *Service) GetModelStats() []ModelStatsEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	byModel := make(map[string]*ModelStatsEntry)
	for _, r := range s.records {
		entry, ok := byModel[r.Model]
		if !ok {
			entry = &ModelStatsEntry{Model: r.Model}
			byModel[r.Model] = entry
		}
		entry.TotalRequests += r.RequestCount
	}
	if len(byModel) == 0 {
		return nil
	}
	result := make([]ModelStatsEntry, 0, len(byModel))
	for _, v := range byModel {
		if v.TotalRequests > 0 {
			v.ErrorRate = float64(v.TotalErrors) / float64(v.TotalRequests)
		}
		result = append(result, *v)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].TotalRequests > result[j].TotalRequests
	})
	return result
}

// AttachAttestation stores the E2E usage attestation a seller node
// produced for a sealed market call on the usage record that call
// created. The attestation is only computable after the local chain
// has served the call (and therefore after the record was written),
// so it is attached afterwards, located by the relay's billing
// request id. The full log is rewritten so the value survives
// restarts. Returns false when no unattested record matches.
func (s *Service) AttachAttestation(relayRequestID, attestation string) bool {
	if relayRequestID == "" || attestation == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.records) - 1; i >= 0; i-- {
		if s.records[i].RelayRequestID == relayRequestID && s.records[i].Attestation == "" {
			s.records[i].Attestation = attestation
			s.persist()
			return true
		}
	}
	return false
}
