package gateway

import (
	"net/http"
	"sort"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/mitm"
	"github.com/SeasAGI/SeasAGI-Client/internal/routing"
)

// mitmDecision describes the result of one MITM routing decision.
type mitmDecision struct {
	// Intercepted indicates the request carries the MITM marker (used for the [MITM] log tag, even when not rewritten).
	Intercepted bool
	// Matched indicates a "rewrite" action (combo/model) was hit, used for Grant priority decisions.
	Matched bool
	// Target is the source tool ID.
	Target string
	// RuleID is the matched rule ID (empty when the default action is hit).
	RuleID string
	// RequestedModel is the original model name issued by the tool.
	RequestedModel string
	// ResolvedTarget is the rewritten target (Combo name or logical model name); empty when not rewritten.
	ResolvedTarget string
	// GrantID is the subscription grant ID specified when market_asset is hit.
	GrantID string
	// Constraints are request-level constraints injected with the mapping.
	Constraints map[string]any
	// HeaderMismatch indicates X-SeasAGI-MITM-Target disagrees with the Original-Host lookup (possibly forged).
	HeaderMismatch bool
}

// enterpriseRoutingRulesFn reads enterprise-delivered rules. It is a
// package-level variable so tests can inject rules without network access; the
// default behavior is unchanged.
var enterpriseRoutingRulesFn = mitm.EnterpriseRoutingRules

// effectiveMITMRouting merges local rules with enterprise-delivered rules (enterprise rules last; see sortedMITMRules).
func effectiveMITMRouting(cfg config.MITMRoutingConfig) config.MITMRoutingConfig {
	ent := enterpriseRoutingRulesFn()
	if len(ent) == 0 {
		return cfg
	}
	merged := cfg
	merged.Rules = append(append([]config.MITMRoutingRule{}, cfg.Rules...), ent...)
	return merged
}

// resolveMITMRoute decides MITM request routing rewrites based on the source marker header and config.
// It takes effect only when the request carries the X-SeasAGI-MITM marker and config is enabled; otherwise it returns the zero value (no intervention).
func resolveMITMRoute(header http.Header, cfg config.MITMRoutingConfig, requestedModel string) mitmDecision {
	if header.Get(config.HeaderMITMSource) != "1" || !cfg.Enabled {
		return mitmDecision{}
	}

	decision := mitmDecision{
		Intercepted:    true,
		Target:         header.Get(config.HeaderMITMTarget),
		RequestedModel: requestedModel,
	}

	// Header consistency check: use Original-Host to look up the tool ID and compare it with the declared Target (Q5/P2-13).
	if host := header.Get(config.HeaderMITMHost); host != "" && decision.Target != "" {
		if td := mitm.ResolveTarget(host); td != nil && !strings.EqualFold(td.ID, decision.Target) {
			decision.HeaderMismatch = true
		}
	}

	target := decision.Target
	path := header.Get(config.HeaderMITMEndpoint)

	for _, rule := range sortedMITMRules(cfg.Rules) {
		if !mitmRuleMatches(rule, target, path, requestedModel) {
			continue
		}
		applyMITMAction(&decision, rule.Action, rule.ComboName, rule.Model, rule.GrantID, rule.Constraints, rule.ID)
		return decision
	}

	applyMITMAction(&decision, cfg.DefaultAction, cfg.DefaultCombo, cfg.DefaultModel, "", nil, "")
	return decision
}

// applyMITMAction writes the action result into the decision. combo/model/market_asset are treated as "matched rewrite".
func applyMITMAction(decision *mitmDecision, action, comboName, model, grantID string, constraints map[string]any, ruleID string) {
	decision.RuleID = ruleID
	switch action {
	case config.MITMActionCombo:
		decision.Matched = true
		decision.ResolvedTarget = comboName
		decision.Constraints = constraints
	case config.MITMActionModel:
		decision.Matched = true
		decision.ResolvedTarget = model
		decision.Constraints = constraints
	case config.MITMActionMarketAsset:
		// Direct subscription asset selection: do not rewrite the model name; forwarding uses the grant instead.
		decision.Matched = true
		decision.GrantID = grantID
		decision.Constraints = constraints
	default: // passthrough
		decision.Matched = false
	}
}

// sortedMITMRules returns enabled rules ordered by "local rules first, enterprise rules last", then by ascending priority (smaller first);
// rules at the same level keep their configured order.
func sortedMITMRules(rules []config.MITMRoutingRule) []config.MITMRoutingRule {
	enabled := make([]config.MITMRoutingRule, 0, len(rules))
	for _, rule := range rules {
		if rule.Enabled {
			enabled = append(enabled, rule)
		}
	}
	isEnterprise := func(r config.MITMRoutingRule) bool {
		return r.Source == config.MITMRuleSourceEnterprise
	}
	sort.SliceStable(enabled, func(i, j int) bool {
		ei, ej := isEnterprise(enabled[i]), isEnterprise(enabled[j])
		if ei != ej {
			return !ei // local (non-enterprise) first, enterprise last
		}
		return enabled[i].Priority < enabled[j].Priority
	})
	return enabled
}

// marketFirstForCombo reports whether "market first" (P3-21) is enabled for this Combo:
// it defaults to enabled when the Combo is missing or not explicitly disabled (MarketPriority == nil), preserving existing behavior.
func marketFirstForCombo(combo config.ModelCombo, ok bool) bool {
	if !ok || combo.MarketPriority == nil {
		return true
	}
	return *combo.MarketPriority
}

// mitmRuleMatches reports whether a rule matches (all three dimensions must be satisfied).
func mitmRuleMatches(rule config.MITMRoutingRule, target, path, model string) bool {
	if rule.TargetID != "" && rule.TargetID != "*" && !strings.EqualFold(rule.TargetID, target) {
		return false
	}
	if rule.EndpointPath != "" && !strings.HasPrefix(path, rule.EndpointPath) {
		return false
	}
	if rule.RequestModel != "" && !matchMITMModel(rule.RequestModel, model) {
		return false
	}
	return true
}

// matchMITMModel matches the request model: prefix match when it ends with `*`, otherwise exact match.
func matchMITMModel(pattern, model string) bool {
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(model, strings.TrimSuffix(pattern, "*"))
	}
	return pattern == model
}

// splitMarketGrantSteps separates Token market Grant virtual channel steps from the remaining steps in the routing plan.
func splitMarketGrantSteps(plan []routing.PlanStep) (grantSteps, rest []routing.PlanStep) {
	for _, step := range plan {
		if step.Channel.Source == "market_grant" {
			grantSteps = append(grantSteps, step)
			continue
		}
		rest = append(rest, step)
	}
	return grantSteps, rest
}

// grantIDFromChannelID extracts the Grant ID from the virtual channel ID (grant://{id}).
func grantIDFromChannelID(channelID string) string {
	return strings.TrimPrefix(channelID, config.MarketGrantChannelPrefix)
}
