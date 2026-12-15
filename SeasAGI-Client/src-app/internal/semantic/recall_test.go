package semantic

import (
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/routing"
)

func pilotItems() []Item {
	return []Item{
		{ID: "ch-coder", Name: "DeepSeek Coder free", Models: []string{"deepseek-coder"}, Tags: []string{"free", "code"}},
		{ID: "ch-flash", Name: "Gemini Flash free", Models: []string{"gemini-2.5-flash"}, Tags: []string{"free", "fast"}},
		{ID: "ch-image", Name: "Flux image channel", Models: []string{"flux-pro"}, Tags: []string{"image"}},
		{ID: "ch-plain", Name: "Generic pool", Models: []string{"llama-3.3"}, Tags: []string{"free"}},
	}
}

func TestRecallPilotScopeGuard(t *testing.T) {
	q := Query{Judgment: routing.Judgment{Scenario: "code_logic"}, Text: "write code"}
	if got := Recall("chat_routing", q, pilotItems(), nil, 3); got != nil {
		t.Fatalf("non-pilot scene returned %v, want nil (pilot is allowlist-scoped)", got)
	}
	if got := Recall("free_channels", q, pilotItems(), nil, 3); len(got) == 0 {
		t.Fatal("pilot scene returned nothing")
	}
}

func TestRecallFusesSources(t *testing.T) {
	// Code request mentioning deepseek: keyword + scenario both point at
	// ch-coder; evidence ranking prefers ch-flash. Fusion should still
	// put ch-coder first (two sources beat one), with ranks recorded.
	q := Query{
		Judgment: routing.Judgment{Scenario: "code_logic", TaskType: "code"},
		Text:     "use deepseek to write a function",
	}
	got := Recall("free_channels", q, pilotItems(), []string{"ch-flash", "ch-coder"}, 4)
	if len(got) == 0 || got[0].Item.ID != "ch-coder" {
		t.Fatalf("top = %+v, want ch-coder first", got)
	}
	top := got[0]
	if top.Ranks["keyword"] != 1 || top.Ranks["scenario"] != 1 || top.Ranks["evidence"] != 2 {
		t.Fatalf("top ranks = %v, want keyword 1 / scenario 1 / evidence 2", top.Ranks)
	}
	if top.Source != "rrf-pilot" {
		t.Fatalf("source = %q", top.Source)
	}
	// The image channel has no affinity with a code request and no
	// keyword hit: it must not be recalled at all.
	for _, s := range got {
		if s.Item.ID == "ch-image" {
			t.Fatal("ch-image recalled for a code query")
		}
	}
}

func TestFuseRRFMath(t *testing.T) {
	items := []Item{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	fused := Fuse(map[string][]string{
		"s1": {"a", "b", "c"},
		"s2": {"b", "a", "c"},
	}, items, 60)
	// a: 1/61 + 1/62; b: 1/62 + 1/61 (equal) -> tie broken by ID; c last.
	if len(fused) != 3 || fused[2].Item.ID != "c" {
		t.Fatalf("fused = %+v, want c last", fused)
	}
	if fused[0].Score != fused[1].Score {
		t.Fatalf("a and b should tie: %v vs %v", fused[0].Score, fused[1].Score)
	}
}
