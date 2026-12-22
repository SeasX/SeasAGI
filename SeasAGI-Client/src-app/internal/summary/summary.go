// Package summary maintains standing summaries: compact, evidence-backed
// profiles of channel health and user preference that are refreshed
// incrementally in the background instead of recomputed per request.
//
// The pattern is borrowed from standing "mental models": define the
// profile once, refresh it on a cadence, and let every consumer — the UI,
// routing suggestions, diagnostics — read the same snapshot. Every figure
// carries its evidence (sample count) and the snapshot carries its
// generation time, so a reader can always tell how much to trust it and
// how stale it is.
package summary

import (
	"sort"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
	"github.com/SeasAGI/SeasAGI-Client/internal/routing"
)

// ChannelHealth is one channel's standing health profile.
type ChannelHealth struct {
	ChannelID     string  `json:"channel_id"`
	Status        string  `json:"status"` // healthy / degraded / down / unknown
	Samples       int     `json:"samples"`
	SuccessRate   float64 `json:"success_rate"`
	RateLimitRate float64 `json:"rate_limit_rate"`
	AvgDurationMs float64 `json:"avg_duration_ms"`
	LastSeenAt    string  `json:"last_seen_at"` // newest log entry for this channel
}

// PreferenceProfile is the user's standing usage-preference profile.
type PreferenceProfile struct {
	TopModels    []CountedItem `json:"top_models"`
	TopScenarios []CountedItem `json:"top_scenarios"`
	// ScenarioPicks maps a scenario to the channel the routing instinct
	// currently suggests for it (suggest mode; evidence in the instinct
	// table, not duplicated here).
	ScenarioPicks map[string]string `json:"scenario_picks"`
}

// CountedItem is a label with its evidence count.
type CountedItem struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Summary is one standing-summary snapshot.
type Summary struct {
	GeneratedAt     time.Time         `json:"generated_at"`
	EvidenceSamples int               `json:"evidence_samples"` // log entries the snapshot was built from
	Channels        []ChannelHealth   `json:"channels"`
	Preferences     PreferenceProfile `json:"preferences"`
}

// Build computes a summary from request logs and the routing-instinct
// table. It is a pure function: the Store below owns caching/refresh.
func Build(entries []logs.RequestLog, instinct []routing.ChannelScenarioStat, now time.Time) Summary {
	type agg struct {
		samples, success, limited int
		durationSum               float64
		lastSeen                  string
	}
	byChannel := make(map[string]*agg)
	modelCount := make(map[string]int)
	scenarioCount := make(map[string]int)
	for _, e := range entries {
		if e.LogicalModelName != "" {
			modelCount[e.LogicalModelName]++
		}
		if e.IntentScenario != "" {
			scenarioCount[e.IntentScenario]++
		}
		if e.ChannelID == "" {
			continue
		}
		a := byChannel[e.ChannelID]
		if a == nil {
			a = &agg{}
			byChannel[e.ChannelID] = a
		}
		a.samples++
		if e.Status == "success" || (e.HTTPStatus >= 200 && e.HTTPStatus < 300) {
			a.success++
		}
		if e.HTTPStatus == 429 {
			a.limited++
		}
		a.durationSum += e.DurationMs
		if e.CreatedAt > a.lastSeen {
			a.lastSeen = e.CreatedAt
		}
	}

	channels := make([]ChannelHealth, 0, len(byChannel))
	for id, a := range byChannel {
		h := ChannelHealth{ChannelID: id, Samples: a.samples, LastSeenAt: a.lastSeen}
		if a.samples > 0 {
			h.SuccessRate = float64(a.success) / float64(a.samples)
			h.RateLimitRate = float64(a.limited) / float64(a.samples)
			h.AvgDurationMs = a.durationSum / float64(a.samples)
		}
		h.Status = healthStatus(a.samples, h.SuccessRate, h.RateLimitRate)
		channels = append(channels, h)
	}
	sort.Slice(channels, func(i, j int) bool { return channels[i].ChannelID < channels[j].ChannelID })

	picks := make(map[string]string)
	seenScenario := make(map[string]bool)
	for _, st := range instinct {
		if seenScenario[st.Scenario] {
			continue
		}
		seenScenario[st.Scenario] = true
		if ranked := routing.SuggestForScenario(instinct, st.Scenario, 5); len(ranked) > 0 {
			picks[st.Scenario] = ranked[0].ChannelID
		}
	}

	return Summary{
		GeneratedAt:     now,
		EvidenceSamples: len(entries),
		Channels:        channels,
		Preferences: PreferenceProfile{
			TopModels:     topCounted(modelCount, 5),
			TopScenarios:  topCounted(scenarioCount, 5),
			ScenarioPicks: picks,
		},
	}
}

// healthStatus derives the standing status from evidence. Fewer than 5
// samples is honestly "unknown" — a profile must not pretend otherwise.
func healthStatus(samples int, successRate, rateLimitRate float64) string {
	switch {
	case samples < 5:
		return "unknown"
	case successRate >= 0.95 && rateLimitRate < 0.05:
		return "healthy"
	case successRate >= 0.80:
		return "degraded"
	default:
		return "down"
	}
}

func topCounted(counts map[string]int, n int) []CountedItem {
	items := make([]CountedItem, 0, len(counts))
	for name, c := range counts {
		items = append(items, CountedItem{Name: name, Count: c})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Count != items[j].Count {
			return items[i].Count > items[j].Count
		}
		return items[i].Name < items[j].Name
	})
	if len(items) > n {
		items = items[:n]
	}
	return items
}

// Store is the standing-summary cache: one snapshot, refreshed at most
// once per TTL, shared by every consumer. Refresh is incremental in the
// only sense that matters here — readers never pay the build cost, and
// the snapshot's GeneratedAt/evidence make its freshness explicit.
type Store struct {
	mu       sync.RWMutex
	snapshot Summary
	built    bool
	ttl      time.Duration
}

// NewStore creates a Store with the given refresh TTL.
func NewStore(ttl time.Duration) *Store {
	if ttl <= 0 {
		ttl = time.Minute
	}
	return &Store{ttl: ttl}
}

// Get returns the current snapshot, rebuilding it through load when it is
// older than the TTL. load supplies the raw evidence (logs + instinct).
func (s *Store) Get(load func() ([]logs.RequestLog, []routing.ChannelScenarioStat)) Summary {
	s.mu.RLock()
	if s.built && time.Since(s.snapshot.GeneratedAt) < s.ttl {
		snap := s.snapshot
		s.mu.RUnlock()
		return snap
	}
	s.mu.RUnlock()

	entries, instinct := load()
	snap := Build(entries, instinct, time.Now())

	s.mu.Lock()
	s.snapshot = snap
	s.built = true
	s.mu.Unlock()
	return snap
}

// Invalidate forces the next Get to rebuild (e.g. after a config change).
func (s *Store) Invalidate() {
	s.mu.Lock()
	s.built = false
	s.mu.Unlock()
}

var defaultStore = NewStore(time.Minute)

// DefaultStore is the process-wide standing summary shared by the UI and
// routing consumers.
func DefaultStore() *Store { return defaultStore }
