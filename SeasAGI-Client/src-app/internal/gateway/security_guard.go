package gateway

import (
	"os"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/security"
)

// Shared entity-detection state (MAG-5). The cache is keyed by
// SHA-256(EntityRulesVersion + text) so a rule bump invalidates old results; it
// stores only spans/labels, never the raw request text.
var (
	entityDetectionCache = security.NewDetectionCache(security.EntityRulesVersion, 10*time.Minute, 2048)
	sharedEntityDetector = security.NewGuardedDetector(entityDetectionCache, 2*time.Second, security.FailClosed)
)

// securityGuard performs content governance on the gateway main chain:
//   - pre_call: prompt injection detection, PII/DLP masking
//   - post_call: response-side PII detection (log only, do not rewrite the response)
//   - Outbound error sanitization: strip internal info such as file paths, stack traces, and intranet hosts
//
// Rules run via the security.Engine registry and support four modes: off/warn/mask/block.
// Hits go into an in-memory ring buffer so the settings page can view recent hits.
type securityGuard struct {
	engine         *security.Engine
	sanitizer      *security.ErrorSanitizer
	entityDetector *security.GuardedDetector
	modelGuardrail *security.ModelGuardrail
}

func newSecurityGuard() *securityGuard {
	engine := security.NewEngine()
	security.RegisterBuiltinGuardrails(engine)
	// The model detector is disabled by default (empty Endpoint): registered but makes no outbound calls.
	modelGuardrail := security.NewModelGuardrail(security.ModelGuardrailConfig{})
	engine.Register(modelGuardrail)
	return &securityGuard{
		engine:         engine,
		sanitizer:      security.NewErrorSanitizer(true),
		entityDetector: sharedEntityDetector,
		modelGuardrail: modelGuardrail,
	}
}

// injectionFinding is a concise view of the prompt injection detection result.
type injectionFinding struct {
	Detected bool
	Severity string
	Pattern  string
	// Block being true means the request should be blocked per policy (override takes precedence over legacy config).
	Block bool
	// Reason is the machine-readable block code returned to the caller.
	Reason string
	// Detail is the human-readable block message returned to the caller.
	Detail string
	// EntityHits counts explainable entity detections (card/phone/ID) that were
	// not already masked by the pii_dlp guardrail (MAG-5).
	EntityHits int
	// EntityLabels lists the distinct entity labels that were detected.
	EntityLabels []string
}

// policyMap maps SecurityConfig to rule -> mode.
func policyMap(cfg config.SecurityConfig) map[string]security.Mode {
	injDefault := security.ModeOff
	switch cfg.PromptInjectionAction {
	case config.PromptInjectionLog:
		injDefault = security.ModeWarn
	case config.PromptInjectionBlock:
		injDefault = security.ModeBlock
	}
	piiDefault := security.ModeOff
	if cfg.PIIMaskingEnabled {
		piiDefault = security.ModeMask
	}
	policies := map[string]security.Mode{
		"injection":    injDefault,
		"pii_dlp":      piiDefault,
		"response_pii": security.ModeWarn,
	}
	// Model detector: disabled by default; once enabled it only allows warn or block (it cannot locate a maskable fragment).
	modelMode := security.ModeOff
	if cfg.ModelGuardrailEnabled {
		modelMode = security.ModeFromString(cfg.ModelGuardrailAction, security.ModeBlock)
		if modelMode != security.ModeWarn {
			modelMode = security.ModeBlock
		}
	}
	policies["model_guardrail"] = modelMode
	for rule, raw := range cfg.GuardrailOverrides {
		policies[rule] = security.ModeFromString(raw, policies[rule])
	}
	return policies
}

func (g *securityGuard) configure(cfg config.SecurityConfig) {
	if g == nil || g.engine == nil {
		return
	}
	for rule, mode := range policyMap(cfg) {
		g.engine.SetPolicy(rule, mode)
	}
	if g.modelGuardrail != nil {
		g.modelGuardrail.Configure(security.ModelGuardrailConfig{
			Enabled:  cfg.ModelGuardrailEnabled,
			Endpoint: cfg.ModelGuardrailEndpoint,
			Model:    cfg.ModelGuardrailModel,
			// The API Key is read only from an environment variable, avoiding plaintext in config or export files.
			APIKey:        strings.TrimSpace(os.Getenv("SEASAGI_MODEL_GUARDRAIL_API_KEY")),
			Threshold:     cfg.ModelGuardrailThreshold,
			OnUnavailable: cfg.ModelGuardrailOnUnavailable,
			Timeout:       time.Duration(cfg.ModelGuardrailTimeoutMs) * time.Millisecond,
		})
	}
}

// governRequestBody performs pre_call governance on the raw request body: first run injection detection,
// then mask PII/DLP in messages per policy (in-place rewrite). Returns the injection finding and masking hit count.
func (g *securityGuard) governRequestBody(cfg config.SecurityConfig, rawBody map[string]any) (injectionFinding, int) {
	if g == nil || rawBody == nil {
		return injectionFinding{}, 0
	}
	rawMsgs, ok := rawBody["messages"].([]any)
	if !ok || len(rawMsgs) == 0 {
		return injectionFinding{}, 0
	}

	msgs := make([]map[string]any, 0, len(rawMsgs))
	for _, m := range rawMsgs {
		if mm, ok := m.(map[string]any); ok {
			msgs = append(msgs, mm)
		}
	}

	return g.runPreCall(cfg, msgs)
}

// governTextFields applies the same pre-call governance to explicit textual
// fields of non-chat requests (e.g. images prompt, audio input, embeddings
// input). Each field is scanned as a single user message; masked content is
// written back in place and callers re-serialize the body when maskedHits > 0.
func (g *securityGuard) governTextFields(cfg config.SecurityConfig, rawBody map[string]any, fields ...string) (injectionFinding, int) {
	if g == nil || rawBody == nil {
		return injectionFinding{}, 0
	}
	finding := injectionFinding{}
	maskedHits := 0
	for _, field := range fields {
		text, ok := rawBody[field].(string)
		if !ok || text == "" {
			continue
		}
		msgs := []map[string]any{{"role": "user", "content": text}}
		fieldFinding, fieldHits := g.runPreCall(cfg, msgs)
		mergeFinding(&finding, fieldFinding)
		maskedHits += fieldHits
		if fieldHits > 0 {
			if masked, ok := msgs[0]["content"].(string); ok {
				rawBody[field] = masked
			}
		}
		if finding.Block {
			return finding, maskedHits
		}
	}
	return finding, maskedHits
}

// runPreCall executes the pre_call guardrails and entity detection on a set of
// messages, returning the aggregated finding and the number of masked hits.
func (g *securityGuard) runPreCall(cfg config.SecurityConfig, msgs []map[string]any) (injectionFinding, int) {
	g.configure(cfg)
	res := g.engine.Run(security.StagePreCall, &security.Input{Messages: msgs})

	finding := injectionFinding{}
	maskedHits := 0
	for _, f := range res.Findings {
		switch {
		case strings.HasPrefix(f.Rule, "guardrail_unregistered:"):
			// Fail closed: config referenced a guardrail that is not registered.
			finding.Detected = true
			finding.Severity = f.Severity
			finding.Pattern = f.Sample
			finding.Block = true
			finding.Reason = "guardrail_unregistered"
			finding.Detail = "Request blocked by security policy: guardrail " +
				strings.TrimPrefix(f.Rule, "guardrail_unregistered:") + " is not registered"
		case strings.HasPrefix(f.Rule, "injection"):
			finding.Detected = true
			finding.Severity = f.Severity
			finding.Pattern = f.Sample
			if f.Mode == security.ModeBlock {
				finding.Block = true
				finding.Reason = "prompt_injection_blocked"
				finding.Detail = "Request blocked by security policy: potential prompt injection detected"
			}
		case strings.HasPrefix(f.Rule, "pii_dlp"):
			maskedHits++
		case strings.HasPrefix(f.Rule, "model_guardrail"):
			finding.Detected = true
			finding.Severity = f.Severity
			// Only the rule name is backfilled, never any raw text fragment.
			finding.Pattern = f.Rule
			if f.Mode == security.ModeBlock {
				finding.Block = true
				switch {
				case strings.HasSuffix(f.Rule, ":detector_unavailable"):
					finding.Reason = "guardrail_detector_unavailable"
					finding.Detail = "Request blocked by security policy: model guardrail detector is unavailable"
				case strings.HasSuffix(f.Rule, ":work_budget_exceeded"):
					finding.Reason = "guardrail_work_budget_exceeded"
					finding.Detail = "Request blocked by security policy: model guardrail work budget exceeded"
				default:
					finding.Reason = "model_guardrail_blocked"
					finding.Detail = "Request blocked by security policy: unsafe content detected"
				}
			}
		}
	}

	// MAG-5: explainable entity detection (card / CN phone / CN ID) runs after the
	// existing guardrails. It runs on the post-mask content, so entities already
	// covered by pii_dlp masking are not masked twice.
	g.applyEntityGovernance(cfg, msgs, &finding, &maskedHits)
	return finding, maskedHits
}

// mergeFinding folds a per-field finding into the aggregate; a blocking finding
// always wins so callers can reject as early as possible.
func mergeFinding(dst *injectionFinding, src injectionFinding) {
	if dst == nil {
		return
	}
	if src.Detected && !dst.Detected {
		dst.Detected = true
		dst.Severity = src.Severity
		dst.Pattern = src.Pattern
	}
	if src.Block {
		dst.Block = true
	}
	if src.Reason != "" && dst.Reason == "" {
		dst.Reason = src.Reason
	}
	if src.Detail != "" && dst.Detail == "" {
		dst.Detail = src.Detail
	}
	dst.EntityHits += src.EntityHits
	dst.EntityLabels = appendEntityLabels(dst.EntityLabels, entityLabelsToEntities(src.EntityLabels))
}

// entityLabelsToEntities adapts label strings back to the entity list expected
// by appendEntityLabels so label de-duplication is shared.
func entityLabelsToEntities(labels []string) []security.Entity {
	out := make([]security.Entity, 0, len(labels))
	for _, label := range labels {
		out = append(out, security.Entity{Label: label})
	}
	return out
}

// applyEntityGovernance scans message text with the guarded entity detector and
// applies the pii_dlp policy mode:
//   - block: detection failure/timeout is fail-closed (request blocked); on hits a finding is recorded.
//   - mask:  uncovered entities are masked in place and counted.
//   - warn:  hits are only recorded.
//   - off:   no entity scan (default configuration, preserving existing behavior).
func (g *securityGuard) applyEntityGovernance(cfg config.SecurityConfig, msgs []map[string]any, finding *injectionFinding, maskedHits *int) {
	mode := policyMap(cfg)["pii_dlp"]
	if mode == security.ModeOff || finding == nil || maskedHits == nil {
		return
	}
	for _, msg := range msgs {
		content, ok := msg["content"].(string)
		if !ok || content == "" {
			continue
		}
		decision := g.scanEntities(content)
		if !decision.Allowed {
			// Fail closed only under block policy; warn/mask keep the legacy allow-through behavior.
			if mode == security.ModeBlock {
				finding.Detected = true
				finding.Severity = "high"
				finding.Block = true
				finding.Reason = "entity_detection_failed"
				finding.Detail = "Request blocked by security policy: entity detection " + string(decision.Status)
				return
			}
			logging.Warningf("entity detection degraded status=%s error=%s", decision.Status, decision.Error)
			continue
		}
		if len(decision.Entities) == 0 {
			continue
		}
		finding.EntityHits += len(decision.Entities)
		finding.EntityLabels = appendEntityLabels(finding.EntityLabels, decision.Entities)
		if mode == security.ModeMask {
			msg["content"] = maskEntities(content, decision.Entities)
			*maskedHits += len(decision.Entities)
		}
	}
}

// scanEntities runs the guarded detector, falling back to the shared instance.
func (g *securityGuard) scanEntities(input string) security.ScanDecision {
	detector := g.entityDetector
	if detector == nil {
		detector = sharedEntityDetector
	}
	return detector.Scan(input)
}

// maskEntities substitutes each detected span with its explainable replacement.
// Entities are non-overlapping and sorted by position, so masking right-to-left
// keeps earlier byte offsets valid.
func maskEntities(content string, entities []security.Entity) string {
	masked := content
	for i := len(entities) - 1; i >= 0; i-- {
		e := entities[i]
		if e.Start < 0 || e.End > len(masked) || e.Start >= e.End {
			continue
		}
		masked = masked[:e.Start] + e.Replacement + masked[e.End:]
	}
	return masked
}

// appendEntityLabels appends distinct entity labels in detection order.
func appendEntityLabels(labels []string, entities []security.Entity) []string {
	for _, e := range entities {
		seen := false
		for _, existing := range labels {
			if existing == e.Label {
				seen = true
				break
			}
		}
		if !seen {
			labels = append(labels, e.Label)
		}
	}
	return labels
}

// streamToolCallGuardEnabled reports whether the PII policy is configured to intercept tool calls.
// Without it the gateway must not buffer tool-call deltas.
func (g *securityGuard) streamToolCallGuardEnabled(cfg config.SecurityConfig) bool {
	if g == nil || g.engine == nil {
		return false
	}
	mode := policyMap(cfg)["pii_dlp"]
	return mode == security.ModeBlock || mode == security.ModeMask
}

// toolCallArgsBlocked reports whether streamed tool-call arguments violate the PII/DLP policy.
// The gateway holds tool-call deltas until this verdict returns false.
func (g *securityGuard) toolCallArgsBlocked(cfg config.SecurityConfig, args string) bool {
	if g == nil || g.engine == nil || strings.TrimSpace(args) == "" {
		return false
	}
	g.configure(cfg)
	res := g.engine.Run(security.StagePostCall, &security.Input{ToolCalls: []string{args}})
	for _, f := range res.Findings {
		if strings.HasPrefix(f.Rule, "pii_dlp") && (f.Mode == security.ModeBlock || f.Mode == security.ModeMask) {
			return true
		}
	}
	return false
}

// governResponse performs post_call detection on the already-written response body. It only logs hits and does not change the response.
func (g *securityGuard) governResponse(cfg config.SecurityConfig, body string) {
	if g == nil || body == "" {
		return
	}
	g.configure(cfg)
	res := g.engine.Run(security.StagePostCall, &security.Input{Response: body})
	if len(res.Findings) > 0 {
		logging.Warningf("post_call guardrail hit %d finding(s) hook=%s latency=%dms",
			len(res.Findings), res.Hook, res.LatencyMS)
	}
}

// RecentHits returns recent hit records.
func (g *securityGuard) RecentHits(limit int) []security.Finding {
	if g == nil {
		return nil
	}
	return g.engine.RecentHits(limit)
}

// GuardrailHits returns recent content governance hit records (for hot-loaded UI display).
func (s *Service) GuardrailHits(limit int) []security.Finding {
	if s == nil || s.security == nil {
		return nil
	}
	return s.security.RecentHits(limit)
}

// sanitizeError sanitizes external error messages per config; returns the message as-is when disabled.
func (g *securityGuard) sanitizeError(cfg config.SecurityConfig, msg string) string {
	if g == nil || !cfg.ErrorSanitizeEnabled || msg == "" {
		return msg
	}
	return g.sanitizer.Sanitize(msg)
}

// sanitizeClientError sanitizes the error message to be returned to the client using the current security config.
func (s *Service) sanitizeClientError(msg string) string {
	if s == nil || s.security == nil {
		return msg
	}
	return s.security.sanitizeError(s.configSvc.GetSecurityConfig(), msg)
}
