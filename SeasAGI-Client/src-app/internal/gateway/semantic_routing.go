package gateway

import (
	"context"
	"encoding/json"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/semantic"
)

// resolveSemanticModel 在请求模型等于语义别名时，用本地/自托管分类器选择候选模型。
// 返回 applied=false 表示未应用，调用方应保持原有路由逻辑。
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
	// 审计只记录选择/回退/置信度/耗时，不记录用户文本。
	if raw, err := json.Marshal(resolution.Audit(policy.Alias)); err == nil {
		logging.Infof("%s", raw)
	}
	return resolution, true
}
