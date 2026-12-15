// Package ctxeval measures how much key information survives client-side
// context compaction (internal/ctxcompact). It exists so compaction quality
// is a number that can be watched over time, not a feeling.
//
// Two judges are supported. The deterministic judge checks whether each
// planted key fact still appears verbatim after compaction — fast, free,
// and reproducible, so it is what the baseline is computed with. An LLM
// judge can be plugged in through JudgeFunc for semantic retention (a fact
// paraphrased by a summarizer counts as kept); its results are reported
// separately and never mixed into the deterministic baseline.
//
// Evals are deliberately NOT a test gate for retention quality: a low
// retention number is a finding to act on, not a build failure. The tests
// in this package assert the harness itself works (facts are findable
// before compaction, the report is well-formed), not a retention floor.
package ctxeval

import (
	"encoding/json"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/ctxcompact"
)

// Sample is one eval case: a session history plus the key facts planted in
// it. Every fact must appear verbatim in exactly the messages of the
// uncompacted history; the harness verifies that before scoring.
type Sample struct {
	ID       string
	Scenario string
	Messages []map[string]any
	KeyFacts []string
}

// SampleResult is the per-sample outcome.
type SampleResult struct {
	ID              string
	Scenario        string
	FactsTotal      int
	FactsRetained   int
	Retention       float64
	OriginalTokens  int
	CompactedTokens int
	SavedPercent    int
	Compacted       bool
}

// Report aggregates a full eval run.
type Report struct {
	Samples       []SampleResult
	FactsTotal    int
	FactsRetained int
	Retention     float64 // overall key-fact retention, 0..1
	AvgSavedPct   float64 // mean per-sample SavedPercent over compacted samples
}

// JudgeFunc scores one sample semantically: given the sample and the
// compacted history serialized as text, it returns one bool per key fact
// (true = the fact's information survives, verbatim or paraphrased).
type JudgeFunc func(sample Sample, compactedText string) ([]bool, error)

// deepCopyMessages copies the message maps so Compact (which rewrites in
// place) never mutates the sample fixtures.
func deepCopyMessages(in []map[string]any) []map[string]any {
	out := make([]map[string]any, len(in))
	for i, m := range in {
		cp := make(map[string]any, len(m))
		for k, v := range m {
			cp[k] = v
		}
		out[i] = cp
	}
	return out
}

func serialize(messages []map[string]any) string {
	raw, err := json.Marshal(messages)
	if err != nil {
		return ""
	}
	return string(raw)
}

// Evaluate runs compaction over every sample with the deterministic judge.
func Evaluate(samples []Sample, opts ctxcompact.Options) Report {
	return evaluate(samples, opts, nil).Report
}

// EvaluateWithJudge additionally scores retention with an LLM judge and
// returns its aggregate retention separately (0 when no judge is given or
// every judge call fails).
func EvaluateWithJudge(samples []Sample, opts ctxcompact.Options, judge JudgeFunc) (Report, float64) {
	rep := evaluate(samples, opts, judge)
	return rep.Report, rep.judgeRetention
}

type reportWithJudge struct {
	Report
	judgeRetention float64
}

func evaluate(samples []Sample, opts ctxcompact.Options, judge JudgeFunc) reportWithJudge {
	rep := reportWithJudge{}
	var savedSum, savedCount int
	judgeTotal, judgeKept := 0, 0
	for _, s := range samples {
		msgs := deepCopyMessages(s.Messages)
		res := ctxcompact.Compact(msgs, opts)
		text := serialize(res.Messages)
		sr := SampleResult{
			ID:              s.ID,
			Scenario:        s.Scenario,
			FactsTotal:      len(s.KeyFacts),
			OriginalTokens:  res.OriginalTokens,
			CompactedTokens: res.CompactedTokens,
			SavedPercent:    res.SavedPercent,
			Compacted:       res.Compacted,
		}
		for _, fact := range s.KeyFacts {
			if strings.Contains(text, fact) {
				sr.FactsRetained++
			}
		}
		if sr.FactsTotal > 0 {
			sr.Retention = float64(sr.FactsRetained) / float64(sr.FactsTotal)
		}
		rep.Samples = append(rep.Samples, sr)
		rep.FactsTotal += sr.FactsTotal
		rep.FactsRetained += sr.FactsRetained
		if res.Compacted {
			savedSum += res.SavedPercent
			savedCount++
		}
		if judge != nil {
			verdicts, err := judge(s, text)
			if err == nil && len(verdicts) == len(s.KeyFacts) {
				for _, kept := range verdicts {
					judgeTotal++
					if kept {
						judgeKept++
					}
				}
			}
		}
	}
	if rep.FactsTotal > 0 {
		rep.Retention = float64(rep.FactsRetained) / float64(rep.FactsTotal)
	}
	if savedCount > 0 {
		rep.AvgSavedPct = float64(savedSum) / float64(savedCount)
	}
	if judgeTotal > 0 {
		rep.judgeRetention = float64(judgeKept) / float64(judgeTotal)
	}
	return rep
}
