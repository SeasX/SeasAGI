package usage

import (
	"slices"
	"strings"
	"sync"
	"time"
)

// PriceLayer names the layer of the price catalog a price was resolved from.
// Layers are consulted in this priority order:
//
//  1. override — prices the user edited by hand (SavePricing / the local
//     usage file); always win.
//  2. online   — prices synced at runtime from models.dev and cached on disk
//     (see pricing_sync.go).
//  3. static   — the compile-time master table in pricing_data.go, the
//     offline fallback.
type PriceLayer string

const (
	PriceLayerOverride PriceLayer = "override"
	PriceLayerOnline   PriceLayer = "online"
	PriceLayerStatic   PriceLayer = "static"
)

// indexedPrice is one catalog row with its lookup key and name segments
// precomputed, so fuzzy matching does not re-tokenize the catalog per request.
type indexedPrice struct {
	key  string
	segs []string
	// altSegs is segs with dotted versions split ("5.5" -> "5", "5"), used
	// only by the version-spelling fallback pass.
	altSegs []string
	price   ModelPricing
}

type priceIndex struct {
	layer   PriceLayer
	entries []indexedPrice
}

func buildPriceIndex(layer PriceLayer, prices []ModelPricing) priceIndex {
	idx := priceIndex{layer: layer, entries: make([]indexedPrice, 0, len(prices))}
	for _, p := range prices {
		key := normalizeModelName(p.Model)
		if key == "" {
			continue
		}
		segs := modelNameSegments(key)
		alt, _, _ := splitDottedVersions(segs)
		idx.entries = append(idx.entries, indexedPrice{key: key, segs: segs, altSegs: alt, price: p})
	}
	return idx
}

var (
	staticIndexOnce sync.Once
	staticIndex     priceIndex
)

// staticPriceIndex returns the index over the generated master table.
func staticPriceIndex() priceIndex {
	staticIndexOnce.Do(func() {
		staticIndex = buildPriceIndex(PriceLayerStatic, defaultPricing)
	})
	return staticIndex
}

// PriceCatalog holds the runtime price layers (user overrides and synced online
// prices) that are consulted ahead of the static master table.
type PriceCatalog struct {
	mu        sync.RWMutex
	overrides priceIndex
	online    priceIndex

	onlineSource    string
	onlineSourceURL string
	onlineUpdatedAt time.Time
}

// NewPriceCatalog returns an empty catalog; lookups fall straight through to
// the static table until layers are set.
func NewPriceCatalog() *PriceCatalog {
	return &PriceCatalog{
		overrides: priceIndex{layer: PriceLayerOverride},
		online:    priceIndex{layer: PriceLayerOnline},
	}
}

// DefaultCatalog is the process-wide catalog used by LookupPricing (routing,
// optimizer, reconciliation, response cache). It starts empty, so tests and
// offline builds that never start a PricingSyncer see only the static table.
var DefaultCatalog = NewPriceCatalog()

// SetOverrides replaces the user override layer.
func (c *PriceCatalog) SetOverrides(prices []ModelPricing) {
	idx := buildPriceIndex(PriceLayerOverride, prices)
	c.mu.Lock()
	c.overrides = idx
	c.mu.Unlock()
}

// SetOnline replaces the online layer with a synced snapshot.
func (c *PriceCatalog) SetOnline(prices []ModelPricing, source, sourceURL string, updatedAt time.Time) {
	idx := buildPriceIndex(PriceLayerOnline, prices)
	c.mu.Lock()
	c.online = idx
	c.onlineSource = source
	c.onlineSourceURL = sourceURL
	c.onlineUpdatedAt = updatedAt
	c.mu.Unlock()
}

// OnlineCount returns the number of models in the online layer.
func (c *PriceCatalog) OnlineCount() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.online.entries)
}

// OverrideCount returns the number of models in the user override layer.
func (c *PriceCatalog) OverrideCount() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.overrides.entries)
}

// StaticModelCount returns the number of models in the built-in master table.
func StaticModelCount() int { return len(defaultPricing) }

// onlineVersion identifies the online snapshot for price evidence, e.g.
// "models.dev@2026-12-10T08:00:00Z". Empty when no snapshot is loaded.
func (c *PriceCatalog) onlineVersion() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.online.entries) == 0 {
		return ""
	}
	return c.onlineSource + "@" + c.onlineUpdatedAt.UTC().Format(time.RFC3339)
}

func (c *PriceCatalog) onlineIndex() priceIndex {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.online
}

// Lookup resolves a model through override → online → static.
func (c *PriceCatalog) Lookup(model string) (ModelPricing, PriceLayer, bool) {
	c.mu.RLock()
	overrides, online := c.overrides, c.online
	c.mu.RUnlock()
	return resolveCatalog(model, overrides, online, staticPriceIndex())
}

// resolveCatalog resolves a model through the catalog layers. User overrides
// and the synced online catalog are authoritative: once they price a model, a
// row compiled into the static table never shadows them, whether it has the
// same name, a dotted alias ("claude-haiku-4.5") or a snapshot date. The static
// table only prices what the online layers cannot:
//   - models absent from them (or every model before the first sync), and
//   - a priced variant of the matched model that they do not list, such as
//     "claude-opus-5-5-fast" or "gpt-5-mini" when only the base model matched.
func resolveCatalog(model string, overrides, online, static priceIndex) (ModelPricing, PriceLayer, bool) {
	p, layer, ok := resolvePricing(model, overrides, online)
	if !ok {
		return resolvePricing(model, static)
	}
	if sp, _, sok := resolvePricing(model, static); sok && isPricedVariantOf(sp.Model, p.Model) {
		return sp, PriceLayerStatic, true
	}
	return p, layer, true
}

// isPricedVariantOf reports whether variant names base plus at least one extra
// non-numeric segment ("fast", "mini", "pro"). Purely numeric extras are
// snapshot dates or dotted aliases of the same model and do not count.
func isPricedVariantOf(variant, base string) bool {
	vs, _, _ := splitDottedVersions(modelNameSegments(normalizeModelName(variant)))
	bs, _, _ := splitDottedVersions(modelNameSegments(normalizeModelName(base)))
	if len(bs) == 0 || len(vs) <= len(bs) {
		return false
	}
	for start := 0; start+len(bs) <= len(vs); start++ {
		if !slices.Equal(vs[start:start+len(bs)], bs) {
			continue
		}
		for i, seg := range vs {
			if i >= start && i < start+len(bs) {
				continue
			}
			if strings.IndexFunc(seg, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
				return true
			}
		}
	}
	return false
}

// LookupPricing returns the canonical pricing entry for a model. It is used by
// other packages (e.g. config routing) so that all cost estimates share one
// catalog: user overrides, then synced online prices, then the static table.
func LookupPricing(model string) (ModelPricing, bool) {
	p, _, ok := DefaultCatalog.Lookup(model)
	return p, ok
}

// lookupIn resolves a model against a single price list (used for the shadow
// price list), with the same exact-then-segment matching as the catalog.
func lookupIn(pricing []ModelPricing, model string) (ModelPricing, bool) {
	p, _, ok := resolvePricing(model, buildPriceIndex(PriceLayerOverride, pricing))
	return p, ok
}

// normalizeModelName lower-cases and trims a model name for matching.
func normalizeModelName(model string) string {
	return strings.ToLower(strings.TrimSpace(model))
}

// modelNameSegments splits a normalized model name into segments. Every
// character other than a-z, 0-9 and '.' is a boundary; a '.' is also a boundary
// unless it sits between two digits, so version numbers such as "4.5" or
// "qwen3.6" stay intact while vendor prefixes such as "us.anthropic.claude"
// split into "us", "anthropic", "claude".
func modelNameSegments(name string) []string {
	raw := strings.FieldsFunc(name, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '.'
	})
	out := make([]string, 0, len(raw))
	for _, seg := range raw {
		if !strings.Contains(seg, ".") {
			out = append(out, seg)
			continue
		}
		start := 0
		for i := 0; i < len(seg); i++ {
			if seg[i] != '.' {
				continue
			}
			if i > 0 && i+1 < len(seg) && isDigit(seg[i-1]) && isDigit(seg[i+1]) {
				continue
			}
			if i > start {
				out = append(out, seg[start:i])
			}
			start = i + 1
		}
		if start < len(seg) {
			out = append(out, seg[start:])
		}
	}
	return out
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// samePrice compares two entries ignoring the model name.
func samePrice(a, b ModelPricing) bool {
	a.Model, b.Model = "", ""
	return a == b
}

// splitDottedVersions splits every segment that still contains a '.' (after
// modelNameSegments only dots between digits remain) into its parts, e.g.
// ["claude","opus","5.5"] -> ["claude","opus","5","5"]. startOK[i]/endOK[i]
// report whether part i begins/ends an original segment, so a match can be
// required not to cut a dotted version in half.
func splitDottedVersions(segs []string) (parts []string, startOK, endOK []bool) {
	for _, seg := range segs {
		pieces := strings.Split(seg, ".")
		for i, piece := range pieces {
			parts = append(parts, piece)
			startOK = append(startOK, i == 0)
			endOK = append(endOK, i == len(pieces)-1)
		}
	}
	return parts, startOK, endOK
}

// segmentQuery is a tokenized lookup name. Nil startOK/endOK mean every
// segment boundary may start or end a match.
type segmentQuery struct {
	segs    []string
	startOK []bool
	endOK   []bool
}

// containsRun reports whether needle appears in the query as a complete,
// contiguous run of segments whose ends fall on allowed boundaries.
func (q segmentQuery) containsRun(needle []string) bool {
	if len(needle) == 0 || len(needle) > len(q.segs) {
		return false
	}
	for start := 0; start+len(needle) <= len(q.segs); start++ {
		last := start + len(needle) - 1
		if q.startOK != nil && (!q.startOK[start] || !q.endOK[last]) {
			continue
		}
		matched := true
		for i, seg := range needle {
			if q.segs[start+i] != seg {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

// resolvePricing looks a model up across layers given in priority order.
//
//  1. Exact (case-insensitive) name match, first layer wins.
//  2. Segment match (after Octopus GetLLMPrice): the catalog name's segments
//     must appear as a complete, contiguous run inside the requested name's
//     segments. This resolves "anthropic/claude-sonnet-4-5",
//     "us.anthropic.claude-sonnet-4-5-20250929-v1:0" or dated ids such as
//     "gpt-5-mini-2025-08-07". The match with the most segments wins (most
//     specific model); on equal specificity the higher-priority layer wins.
//     If the winning layer has several equally specific matches with different
//     prices, the name is ambiguous and nothing is returned, so the caller
//     falls back instead of guessing.
//  3. Version-spelling fallback, only when step 2 found nothing at all:
//     aggregators write "anthropic/claude-opus-5.5" for the vendor's
//     "claude-opus-5-5". Runs only when the requested name contains a dotted
//     version; both it and the catalog names are then compared with dotted
//     versions split into their parts. A match may not cut a dotted version
//     of the requested name in half, so "gpt-4.1-turbo" never degrades to
//     "gpt-4".
func resolvePricing(model string, layers ...priceIndex) (ModelPricing, PriceLayer, bool) {
	q := normalizeModelName(model)
	if q == "" {
		return ModelPricing{}, "", false
	}
	for _, layer := range layers {
		for _, e := range layer.entries {
			if e.key == q {
				return e.price, layer.layer, true
			}
		}
	}

	segs := modelNameSegments(q)
	p, layer, found, ambiguous := matchSegments(segmentQuery{segs: segs}, layers, func(e indexedPrice) []string { return e.segs })
	if found || ambiguous {
		return p, layer, found
	}
	alt, startOK, endOK := splitDottedVersions(segs)
	if len(alt) == len(segs) {
		// No dotted version in the query: the fallback cannot add anything.
		return ModelPricing{}, "", false
	}
	p, layer, found, _ = matchSegments(segmentQuery{segs: alt, startOK: startOK, endOK: endOK}, layers, func(e indexedPrice) []string { return e.altSegs })
	return p, layer, found
}

// matchSegments runs one segment-matching pass. ambiguous reports that a best
// match existed but was ambiguous (found is then false).
func matchSegments(q segmentQuery, layers []priceIndex, segsOf func(indexedPrice) []string) (ModelPricing, PriceLayer, bool, bool) {
	var (
		best      ModelPricing
		bestLayer PriceLayer
		bestRank  = -1
		bestCount = 0
		ambiguous bool
	)
	for rank, layer := range layers {
		for _, e := range layer.entries {
			needle := segsOf(e)
			n := len(needle)
			if n == 0 || n < bestCount || !q.containsRun(needle) {
				continue
			}
			switch {
			case n > bestCount:
				best, bestLayer, bestRank, bestCount, ambiguous = e.price, layer.layer, rank, n, false
			case rank == bestRank && !samePrice(e.price, best):
				// Equally specific, same layer, different price: ambiguous.
				ambiguous = true
			}
			// Equal specificity in a lower-priority layer never displaces the
			// higher-priority match.
		}
	}
	if bestRank < 0 {
		return ModelPricing{}, "", false, false
	}
	if ambiguous {
		return ModelPricing{}, "", false, true
	}
	return best, bestLayer, true, false
}
