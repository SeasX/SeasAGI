// Package proxy provides egress IP detection and 1:1 proxy assignment planning.
//
// Status: experimental, not wired into the production path: main/app do not call this package's
// assignment or detection logic, and only this package's tests reference it repo-wide. Reusing it
// requires first completing proxy health checks and failover.
package proxy

// DistributionPlan represents a 1:1 proxy assignment plan.
type DistributionPlan struct {
	Assignments map[string]string // providerName → proxyAddr
	Conflicts   []string          // Providers with conflicts
}

// PlanDistribution plans a 1:1 proxy assignment for providers, preventing multiple providers from sharing the same proxy.
// proxyPool: list of available proxy addresses
// providers: list of provider names that need a proxy assignment
func PlanDistribution(proxyPool []string, providers []string) DistributionPlan {
	assignments := make(map[string]string)
	used := make(map[string]bool)
	var conflicts []string

	for _, provider := range providers {
		assigned := false
		for _, addr := range proxyPool {
			if !used[addr] {
				assignments[provider] = addr
				used[addr] = true
				assigned = true
				break
			}
		}
		if !assigned {
			conflicts = append(conflicts, provider)
		}
	}

	return DistributionPlan{
		Assignments: assignments,
		Conflicts:   conflicts,
	}
}

// ValidateDistribution verifies whether the assignment result satisfies the 1:1 constraint.
func ValidateDistribution(assignments map[string]string) bool {
	seen := make(map[string]string) // proxyAddr → providerName
	for provider, addr := range assignments {
		if existing, ok := seen[addr]; ok {
			// The same proxy is used by two providers
			_ = existing
			return false
		}
		seen[addr] = provider
	}
	return true
}
