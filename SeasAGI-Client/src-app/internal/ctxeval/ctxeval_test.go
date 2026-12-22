package ctxeval

import (
	"strings"
	"testing"
)

func TestBuiltinSamplesFactsArePlanted(t *testing.T) {
	samples := BuiltinSamples()
	if len(samples) != 24 {
		t.Fatalf("BuiltinSamples = %d, want 24", len(samples))
	}
	for _, s := range samples {
		text := serialize(s.Messages)
		for _, fact := range s.KeyFacts {
			if !strings.Contains(text, fact) {
				t.Fatalf("sample %s: key fact %q not present before compaction", s.ID, fact)
			}
		}
		if len(s.KeyFacts) != 4 {
			t.Fatalf("sample %s: %d key facts, want 4", s.ID, len(s.KeyFacts))
		}
	}
}

func TestBaselineReportIsWellFormed(t *testing.T) {
	rep := Evaluate(BuiltinSamples(), BaselineOptions())
	if rep.FactsTotal != 96 {
		t.Fatalf("FactsTotal = %d, want 96", rep.FactsTotal)
	}
	if rep.Retention < 0 || rep.Retention > 1 {
		t.Fatalf("Retention = %v, out of range", rep.Retention)
	}
	compacted := 0
	for _, sr := range rep.Samples {
		if sr.Compacted {
			compacted++
		}
		if sr.CompactedTokens > sr.OriginalTokens {
			t.Fatalf("sample %s grew under compaction: %d -> %d", sr.ID, sr.OriginalTokens, sr.CompactedTokens)
		}
	}
	if compacted == 0 {
		t.Fatal("no sample compacted under baseline options; the fixtures no longer exercise compaction")
	}
	t.Logf("baseline: retention %.3f (%d/%d facts), avg saved %.1f%% over %d compacted samples",
		rep.Retention, rep.FactsRetained, rep.FactsTotal, rep.AvgSavedPct, compacted)
}

func TestEvaluateDoesNotMutateSamples(t *testing.T) {
	samples := BuiltinSamples()
	before := serialize(samples[0].Messages)
	_ = Evaluate(samples, BaselineOptions())
	if after := serialize(samples[0].Messages); after != before {
		t.Fatal("Evaluate mutated the sample fixtures")
	}
}
