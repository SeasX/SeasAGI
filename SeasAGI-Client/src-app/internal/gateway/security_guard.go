package gateway

import (
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/security"
)

// securityGuard performs content governance on the gateway main chain:
//   - pre_call: prompt injection detection, PII/DLP masking
//   - post_call: response-side PII detection (log only, do not rewrite the response)
//   - Outbound error sanitization: strip internal info such as file paths, stack traces, and intranet hosts
//
// Rules run via the security.Engine registry and support four modes: off/warn/mask/block.
// Hits go into an in-memory ring buffer so the settings page can view recent hits.
type securityGuard struct {
	engine    *security.Engine
	sanitizer *security.ErrorSanitizer
}

func newSecurityGuard() *securityGuard {
	engine := security.NewEngine()
	security.RegisterBuiltinGuardrails(engine)
	return &securityGuard{
		engine:    engine,
		sanitizer: security.NewErrorSanitizer(true),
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
			finding.Block = f.Mode == security.ModeBlock
			if finding.Block {
				finding.Reason = "prompt_injection_blocked"
				finding.Detail = "Request blocked by security policy: potential prompt injection detected"
			}
		case strings.HasPrefix(f.Rule, "pii_dlp"):
			maskedHits++
		}
	}
	return finding, maskedHits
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
