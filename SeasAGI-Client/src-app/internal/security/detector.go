package security

import (
	"fmt"
	"time"
)

// FailurePolicy selects the disposition when detection cannot complete
// (timeout, injected error, or panic).
type FailurePolicy string

const (
	// FailClosed denies the request on detection failure. This is the default.
	FailClosed FailurePolicy = "deny"
	// FailOpen allows the request on detection failure.
	FailOpen FailurePolicy = "allow"
)

// DetectionStatus describes how a ScanDecision was produced.
type DetectionStatus string

const (
	StatusOK      DetectionStatus = "ok"
	StatusCached  DetectionStatus = "cached"
	StatusTimeout DetectionStatus = "timeout"
	StatusError   DetectionStatus = "error"
)

// ScanDecision is the fail-closed wrapper's verdict.
type ScanDecision struct {
	Allowed   bool            `json:"allowed"`
	Status    DetectionStatus `json:"status"`
	Entities  []Entity        `json:"entities,omitempty"`
	Error     string          `json:"error,omitempty"`
	LatencyMS int64           `json:"latency_ms"`
}

// GuardedDetector wraps entity detection with a cache, a timeout, and a failure
// policy. On timeout or internal error it returns the policy disposition
// (deny by default) instead of silently allowing the input through.
type GuardedDetector struct {
	detect  func(string) ([]Entity, error)
	cache   *DetectionCache
	timeout time.Duration
	policy  FailurePolicy
	now     func() time.Time
}

// NewGuardedDetector creates a detector using DetectEntities and an optional
// cache. timeout <= 0 disables the timeout; an empty policy behaves as FailClosed.
func NewGuardedDetector(cache *DetectionCache, timeout time.Duration, policy FailurePolicy) *GuardedDetector {
	return &GuardedDetector{
		detect: func(input string) ([]Entity, error) {
			return DetectEntities(input), nil
		},
		cache:   cache,
		timeout: timeout,
		policy:  policy,
		now:     time.Now,
	}
}

// SetDetectFunc replaces the underlying detection function (used for tests and
// for swapping in alternative recognizers). nil is ignored.
func (g *GuardedDetector) SetDetectFunc(fn func(string) ([]Entity, error)) {
	if g == nil || fn == nil {
		return
	}
	g.detect = fn
}

// Scan runs detection and returns a fail-closed decision.
func (g *GuardedDetector) Scan(input string) ScanDecision {
	start := g.now()
	if input == "" {
		return ScanDecision{Allowed: true, Status: StatusOK}
	}

	if g.cache != nil {
		if cached, ok := g.cache.Get(input); ok {
			return ScanDecision{
				Allowed:   true,
				Status:    StatusCached,
				Entities:  rebuildEntities(input, cached),
				LatencyMS: g.now().Sub(start).Milliseconds(),
			}
		}
	}

	ch := make(chan detectionOutcome, 1)
	fn := g.detect
	if fn == nil {
		fn = func(input string) ([]Entity, error) { return DetectEntities(input), nil }
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				ch <- detectionOutcome{err: fmt.Errorf("entity detection panic: %v", r)}
			}
		}()
		entities, err := fn(input)
		ch <- detectionOutcome{entities: entities, err: err}
	}()

	if g.timeout <= 0 {
		return g.complete(input, <-ch, start)
	}

	timer := time.NewTimer(g.timeout)
	defer timer.Stop()
	select {
	case res := <-ch:
		return g.complete(input, res, start)
	case <-timer.C:
		return g.fail(StatusTimeout, fmt.Sprintf("entity detection timed out after %s", g.timeout), start)
	}
}

// detectionOutcome is the internal result of running a detect function.
type detectionOutcome struct {
	entities []Entity
	err      error
}

func (g *GuardedDetector) complete(input string, res detectionOutcome, start time.Time) ScanDecision {
	if res.err != nil {
		return g.fail(StatusError, res.err.Error(), start)
	}
	if g.cache != nil {
		g.cache.Put(input, res.entities)
	}
	return ScanDecision{
		Allowed:   true,
		Status:    StatusOK,
		Entities:  res.entities,
		LatencyMS: g.now().Sub(start).Milliseconds(),
	}
}

// fail applies the failure policy.
func (g *GuardedDetector) fail(status DetectionStatus, msg string, start time.Time) ScanDecision {
	return ScanDecision{
		Allowed:   g.policy == FailOpen,
		Status:    status,
		Error:     msg,
		LatencyMS: g.now().Sub(start).Milliseconds(),
	}
}

// rebuildEntities expands cached spans/labels back into entities, recomputing
// the masked replacement from the caller's input. Only spans were cached.
func rebuildEntities(input string, cached []CachedEntity) []Entity {
	out := make([]Entity, 0, len(cached))
	for _, ce := range cached {
		if ce.Start < 0 || ce.End > len(input) || ce.Start >= ce.End {
			continue
		}
		out = append(out, Entity{
			Label:       ce.Label,
			Start:       ce.Start,
			End:         ce.End,
			Replacement: maskedReplacement(ce.Label, input[ce.Start:ce.End]),
		})
	}
	return out
}
