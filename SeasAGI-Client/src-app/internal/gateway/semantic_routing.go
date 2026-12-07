package gateway

import (
	"context"
	"encoding/json"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/semantic"
)

// resolveSemanticModel, when the request model equals the semantic alias, uses a local/self-hosted classifier to choose candidate models.
// Returning applied=false means it was not applied, and the caller should keep its existing routing logic.
func (s *Service) resolveSemanticModel(ctx context.Context, policy *config.SemanticRoutingConfig, requestedModel string, messages []map[string]any) (semantic.Resolution, bool) {
	if policy == nil || !policy.Enabled {
		return semantic.Resolution{}, false
	}
	candidates := make([]semantic.Candidate, 0, len(policy.Candidates))
	for _, c := range policy.Candidates {
		candidates = append(candidates, semantic.Candidate{ID: c.ID, Model: c.Model, Description: c.Description})
	}
	resolution, applied := semantic.Resolve(ctx, semantic.Policy{
		Enabled:             policy.Enabled,
		Alias:               policy.Alias,
		Endpoint:            policy.Endpoint,
		Model:               policy.Model,
		ClassifierTimeoutMS: policy.ClassifierTimeoutMS,
		MinConfidence:       policy.MinConfidence,
		DefaultCandidate:    policy.DefaultCandidate,
		Candidates:          candidates,
		MaxInputBytes:       policy.MaxInputBytes,
	}, requestedModel, messages)
	if !applied {
		return resolution, false
	}
	// The audit records only selection/fallback/confidence/latency, never user text.
	if raw, err := json.Marshal(resolution.Audit(policy.Alias)); err == nil {
		logging.Infof("%s", raw)
	}
	return resolution, true
}
