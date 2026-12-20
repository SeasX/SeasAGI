package routing

import (
	"sort"
)

// CostCandidate is a cost-optimized strategy candidate
type CostCandidate struct {
	Model            string
	ChannelID        string
	InputPricePer1M  float64 // Input price per 1M tokens (USD)
	OutputPricePer1M float64 // Output price per 1M tokens (USD)
	HasPricing       bool
}

// CostOptimizedStrategy selects the target with the lowest $/request from the candidate list.
//
// NOTE (2026-12-18, Combo review CB-4): not wired into production routing;
// live cost ordering is sortCandidatesByPolicy via config.ChannelCostFor.
type CostOptimizedStrategy struct {
	estimatedInputTokens  int
	estimatedOutputTokens int
}

// NewCostOptimizedStrategy creates a cost-optimized strategy
// estimatedInputTokens/outputTokens are used to estimate the cost of a single request
func NewCostOptimizedStrategy(estimatedInputTokens, estimatedOutputTokens int) *CostOptimizedStrategy {
	if estimatedInputTokens <= 0 {
		estimatedInputTokens = 1000
	}
	if estimatedOutputTokens <= 0 {
		estimatedOutputTokens = 500
	}
	return &CostOptimizedStrategy{
		estimatedInputTokens:  estimatedInputTokens,
		estimatedOutputTokens: estimatedOutputTokens,
	}
}

// Select selects the lowest-cost candidate from the candidate list
func (s *CostOptimizedStrategy) Select(candidates []CostCandidate) (CostCandidate, error) {
	if len(candidates) == 0 {
		return CostCandidate{}, &RoutingError{Type: "no_candidates", Message: "no candidates available"}
	}

	// Compute the estimated cost of each candidate and sort
	scored := make([]scoredCandidate, len(candidates))
	for i, c := range candidates {
		cost := s.estimateCost(c)
		scored[i] = scoredCandidate{candidate: c, score: cost}
	}

	sort.Slice(scored, func(i, j int) bool {
		// Candidates with pricing come first; those without go last
		if !scored[i].candidate.HasPricing && scored[j].candidate.HasPricing {
			return false
		}
		if scored[i].candidate.HasPricing && !scored[j].candidate.HasPricing {
			return true
		}
		// Both priced or both unpriced → sort by cost
		return scored[i].score < scored[j].score
	})

	return scored[0].candidate, nil
}

// estimateCost estimates the cost of a single request (USD)
func (s *CostOptimizedStrategy) estimateCost(c CostCandidate) float64 {
	if !c.HasPricing {
		return 999999 // No pricing data, sort last
	}
	inputCost := float64(s.estimatedInputTokens) / 1_000_000 * c.InputPricePer1M
	outputCost := float64(s.estimatedOutputTokens) / 1_000_000 * c.OutputPricePer1M
	return inputCost + outputCost
}

type scoredCandidate struct {
	candidate CostCandidate
	score     float64
}
