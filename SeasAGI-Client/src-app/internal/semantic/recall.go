package semantic

import (
	"sort"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/routing"
)

// Multi-recall + RRF pilot (plan #18).
//
// Scope is deliberately narrow: this pilot only serves candidate-rich
// scenes — free channels and Token Market listings — where a request
// must pick a few candidates out of dozens. It is NOT a general routing
// change: PilotScenes is the allowlist, and any other scene gets no
// result (the caller keeps its existing behavior).
//
// Three independent recall sources each rank the candidate set, and
// Reciprocal Rank Fusion merges the rankings. RRF needs no score
// calibration between sources — only ranks — which is why it fits
// sources as different as keyword overlap and historical performance.

// PilotScenes are the only scenes the pilot may serve.
var PilotScenes = map[string]bool{
	"free_channels":   true,
	"market_listings": true,
}

// Item is one recall candidate: a free channel or a market listing.
type Item struct {
	ID     string
	Name   string
	Models []string
	Tags   []string
}

// Query is what the recalls rank against: the typed routing judgment
// (plan #12) plus the raw user text for keyword recall.
type Query struct {
	Judgment routing.Judgment
	Text     string
}

// ScoredItem is a fused result with its per-source ranks kept for
// explainability (rank 0 = source did not recall the item).
type ScoredItem struct {
	Item   Item
	Score  float64
	Ranks  map[string]int // source name -> 1-based rank
	Source string         // always "rrf-pilot"
}

// scenarioModelAffinity maps a judgment scenario to model-name
// fragments that historically serve it well. It encodes routing
// knowledge, not vendor preference: fragments match model IDs.
var scenarioModelAffinity = map[string][]string{
	"code_logic":     {"code", "coder", "deepseek", "qwen", "claude", "gpt"},
	"image_gen":      {"image", "banana", "flux", "dall", "imagen", "seedance"},
	"research_audit": {"claude", "gpt", "gemini", "deepseek"},
	"data_extract":   {"flash", "mini", "haiku", "turbo"},
	"creative":       {"claude", "gpt", "gemini"},
}

// keywordRecall ranks items by token overlap between the query text and
// the item's name/models/tags.
func keywordRecall(q Query, items []Item) []string {
	tokens := tokenSet(q.Text)
	type scored struct {
		id    string
		score int
	}
	var out []scored
	for _, it := range items {
		hay := tokenSet(it.Name + " " + strings.Join(it.Models, " ") + " " + strings.Join(it.Tags, " "))
		score := 0
		for tok := range tokens {
			if hay[tok] {
				score++
			}
		}
		if score > 0 {
			out = append(out, scored{it.ID, score})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	ids := make([]string, len(out))
	for i, s := range out {
		ids[i] = s.id
	}
	return ids
}

// scenarioRecall ranks items whose models match the scenario affinity
// list, earlier affinity fragments ranking higher.
func scenarioRecall(q Query, items []Item) []string {
	affinity := scenarioModelAffinity[q.Judgment.Scenario]
	if len(affinity) == 0 {
		return nil
	}
	type scored struct {
		id    string
		score int
	}
	var out []scored
	for _, it := range items {
		best := -1
		for _, model := range it.Models {
			lm := strings.ToLower(model)
			for rank, frag := range affinity {
				if strings.Contains(lm, frag) && (best < 0 || rank < best) {
					best = rank
				}
			}
		}
		if best >= 0 {
			out = append(out, scored{it.ID, len(affinity) - best})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	ids := make([]string, len(out))
	for i, s := range out {
		ids[i] = s.id
	}
	return ids
}

// Fuse merges ranked ID lists with Reciprocal Rank Fusion:
// score(item) = Σ_sources 1 / (k + rank). k=60 is the standard constant
// from the original RRF paper; it dampens the top ranks so one source
// cannot dominate by itself.
func Fuse(rankings map[string][]string, items []Item, k int) []ScoredItem {
	if k <= 0 {
		k = 60
	}
	byID := make(map[string]Item, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	scores := make(map[string]float64)
	ranks := make(map[string]map[string]int)
	for source, ids := range rankings {
		for i, id := range ids {
			rank := i + 1
			scores[id] += 1.0 / float64(k+rank)
			if ranks[id] == nil {
				ranks[id] = make(map[string]int)
			}
			ranks[id][source] = rank
		}
	}
	out := make([]ScoredItem, 0, len(scores))
	for id, score := range scores {
		out = append(out, ScoredItem{Item: byID[id], Score: score, Ranks: ranks[id], Source: "rrf-pilot"})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Item.ID < out[j].Item.ID
	})
	return out
}

// Recall runs the pilot for one scene. evidenceRanking is the caller's
// historical-evidence order for the same items (for channels: the
// routing-instinct ranking for the query's scenario; for listings: a
// popularity/verification order) — it enters fusion as a third source.
// Returns nil when the scene is outside the pilot allowlist.
func Recall(scene string, q Query, items []Item, evidenceRanking []string, topN int) []ScoredItem {
	if !PilotScenes[scene] {
		return nil
	}
	rankings := map[string][]string{
		"keyword":  keywordRecall(q, items),
		"scenario": scenarioRecall(q, items),
	}
	if len(evidenceRanking) > 0 {
		rankings["evidence"] = evidenceRanking
	}
	fused := Fuse(rankings, items, 60)
	if topN > 0 && len(fused) > topN {
		fused = fused[:topN]
	}
	return fused
}

func tokenSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, tok := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')
	}) {
		if len(tok) >= 2 {
			out[tok] = true
		}
	}
	return out
}
