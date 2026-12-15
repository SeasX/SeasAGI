package summary

import (
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
	"github.com/SeasAGI/SeasAGI-Client/internal/routing"
)

func entry(channel, model, scenario, status string, http int, at string) logs.RequestLog {
	return logs.RequestLog{
		ChannelID: channel, LogicalModelName: model, IntentScenario: scenario,
		Status: status, HTTPStatus: http, DurationMs: 200, CreatedAt: at,
	}
}

func TestBuildChannelHealthStatuses(t *testing.T) {
	var entries []logs.RequestLog
	// good: 20 samples, all success.
	for i := 0; i < 20; i++ {
		entries = append(entries, entry("good", "gpt-5", "code_logic", "success", 200, "2026-12-14T10:00:00Z"))
	}
	// flaky: 10 samples, 8 success, 2 errors → degraded.
	for i := 0; i < 10; i++ {
		st, code := "success", 200
		if i < 2 {
			st, code = "error", 500
		}
		entries = append(entries, entry("flaky", "gpt-5", "code_logic", st, code, "2026-12-14T11:00:00Z"))
	}
	// dead: 10 samples, half success → down.
	for i := 0; i < 10; i++ {
		st, code := "success", 200
		if i%2 == 0 {
			st, code = "error", 502
		}
		entries = append(entries, entry("dead", "claude", "casual", st, code, "2026-12-14T09:00:00Z"))
	}
	// tiny: 2 samples → unknown, however good they look.
	entries = append(entries, entry("tiny", "claude", "casual", "success", 200, "2026-12-14T12:00:00Z"))
	entries = append(entries, entry("tiny", "claude", "casual", "success", 200, "2026-12-14T12:01:00Z"))

	instinct := routing.BuildInstinct(entries)
	sum := Build(entries, instinct, time.Now())
	if sum.EvidenceSamples != len(entries) {
		t.Fatalf("EvidenceSamples = %d, want %d", sum.EvidenceSamples, len(entries))
	}
	byID := make(map[string]ChannelHealth)
	for _, ch := range sum.Channels {
		byID[ch.ChannelID] = ch
	}
	if byID["good"].Status != "healthy" {
		t.Fatalf("good status = %q, want healthy", byID["good"].Status)
	}
	if byID["flaky"].Status != "degraded" {
		t.Fatalf("flaky status = %q, want degraded", byID["flaky"].Status)
	}
	if byID["dead"].Status != "down" {
		t.Fatalf("dead status = %q, want down", byID["dead"].Status)
	}
	if byID["tiny"].Status != "unknown" {
		t.Fatalf("tiny status = %q, want unknown (insufficient evidence)", byID["tiny"].Status)
	}
	if byID["flaky"].LastSeenAt != "2026-12-14T11:00:00Z" {
		t.Fatalf("flaky LastSeenAt = %q", byID["flaky"].LastSeenAt)
	}
	if len(sum.Preferences.TopModels) == 0 || sum.Preferences.TopModels[0].Name != "gpt-5" {
		t.Fatalf("TopModels = %+v, want gpt-5 first", sum.Preferences.TopModels)
	}
	if sum.Preferences.ScenarioPicks["code_logic"] != "good" {
		t.Fatalf("ScenarioPicks[code_logic] = %q, want good", sum.Preferences.ScenarioPicks["code_logic"])
	}
}

func TestStoreCachesWithinTTL(t *testing.T) {
	store := NewStore(time.Minute)
	loads := 0
	load := func() ([]logs.RequestLog, []routing.ChannelScenarioStat) {
		loads++
		return nil, nil
	}
	_ = store.Get(load)
	_ = store.Get(load)
	if loads != 1 {
		t.Fatalf("loads = %d, want 1 (second Get served from cache)", loads)
	}
	store.Invalidate()
	_ = store.Get(load)
	if loads != 2 {
		t.Fatalf("loads = %d after Invalidate, want 2", loads)
	}
}
