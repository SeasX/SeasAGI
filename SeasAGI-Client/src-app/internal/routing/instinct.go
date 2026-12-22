package routing

import (
	"math"
	"sort"

	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
)

// ChannelScenarioStat is one cell of the "routing instinct" table: how a
// channel has actually performed for one intent scenario, distilled from
// recorded request logs. Every rate carries its sample size, and
// Confidence is the Wilson lower bound of the success rate — a channel
// with 3/3 successes does not outrank one with 190/200.
type ChannelScenarioStat struct {
	ChannelID     string  `json:"channel_id"`
	Scenario      string  `json:"scenario"`
	Samples       int     `json:"samples"`
	SuccessRate   float64 `json:"success_rate"`    // 0..1
	RateLimitRate float64 `json:"rate_limit_rate"` // share of HTTP 429 responses, 0..1
	AvgDurationMs float64 `json:"avg_duration_ms"`
	Confidence    float64 `json:"confidence"` // Wilson lower bound (95%) of SuccessRate
}

// BuildInstinct aggregates request logs into channel × scenario stats.
// Logs without a channel or a scenario are skipped: they cannot teach
// routing anything per-channel.
func BuildInstinct(entries []logs.RequestLog) []ChannelScenarioStat {
	type agg struct {
		samples, success, limited int
		durationSum               float64
	}
	cells := make(map[string]*agg)
	order := make([]string, 0)
	for _, e := range entries {
		if e.ChannelID == "" || e.IntentScenario == "" {
			continue
		}
		key := e.ChannelID + "\x00" + e.IntentScenario
		a, ok := cells[key]
		if !ok {
			a = &agg{}
			cells[key] = a
			order = append(order, key)
		}
		a.samples++
		if e.Status == "success" || (e.HTTPStatus >= 200 && e.HTTPStatus < 300) {
			a.success++
		}
		if e.HTTPStatus == 429 {
			a.limited++
		}
		a.durationSum += e.DurationMs
	}
	out := make([]ChannelScenarioStat, 0, len(cells))
	for _, key := range order {
		a := cells[key]
		parts := splitKey(key)
		st := ChannelScenarioStat{
			ChannelID: parts[0],
			Scenario:  parts[1],
			Samples:   a.samples,
		}
		if a.samples > 0 {
			st.SuccessRate = float64(a.success) / float64(a.samples)
			st.RateLimitRate = float64(a.limited) / float64(a.samples)
			st.AvgDurationMs = a.durationSum / float64(a.samples)
			st.Confidence = wilsonLowerBound(a.success, a.samples)
		}
		out = append(out, st)
	}
	return out
}

func splitKey(key string) [2]string {
	for i := 0; i < len(key); i++ {
		if key[i] == 0 {
			return [2]string{key[:i], key[i+1:]}
		}
	}
	return [2]string{key, ""}
}

// wilsonLowerBound is the lower bound of the Wilson score interval for a
// binomial proportion at 95% (z = 1.96). It is what makes small samples
// honest: 3/3 gives ≈0.44, 190/200 gives ≈0.91.
func wilsonLowerBound(success, total int) float64 {
	if total <= 0 {
		return 0
	}
	const z = 1.96
	p := float64(success) / float64(total)
	n := float64(total)
	denom := 1 + z*z/n
	centre := p + z*z/(2*n)
	margin := z * math.Sqrt(p*(1-p)/n+z*z/(4*n*n))
	return (centre - margin) / denom
}

// SuggestForScenario ranks channels for one scenario in suggest mode:
// nothing is applied automatically; the ranking is advice backed by the
// recorded evidence. Cells below minSamples are excluded — advice from
// two requests is noise. Ordering: confidence first, then success rate,
// then lower latency.
func SuggestForScenario(stats []ChannelScenarioStat, scenario string, minSamples int) []ChannelScenarioStat {
	if minSamples <= 0 {
		minSamples = 5
	}
	out := make([]ChannelScenarioStat, 0)
	for _, st := range stats {
		if st.Scenario == scenario && st.Samples >= minSamples {
			out = append(out, st)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Confidence != out[j].Confidence {
			return out[i].Confidence > out[j].Confidence
		}
		if out[i].SuccessRate != out[j].SuccessRate {
			return out[i].SuccessRate > out[j].SuccessRate
		}
		return out[i].AvgDurationMs < out[j].AvgDurationMs
	})
	return out
}
