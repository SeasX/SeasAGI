package security

// RegisterBuiltinGuardrails 注册内置规则：
//   - injection        pre_call    提示注入检测（warn/block）
//   - pii_dlp          pre_call    PII / 私钥 / secret 检测与脱敏（warn/mask/block）
//   - response_pii     post_call   响应侧 PII 检测（只记录，不改写响应）
func RegisterBuiltinGuardrails(e *Engine) {
	if e == nil {
		return
	}
	e.Register(&injectionGuardrail{detector: NewPromptInjectionDetector()})
	e.Register(&dlpGuardrail{matcher: NewDLPMatcher()})
	e.Register(&responseGuardrail{matcher: NewDLPMatcher()})
}

type injectionGuardrail struct {
	detector *PromptInjectionDetector
}

func (g *injectionGuardrail) Name() string { return "injection" }
func (g *injectionGuardrail) Hook() string { return "prompt_injection" }

func (g *injectionGuardrail) Run(in *Input, mode Mode) Result {
	if in == nil || len(in.Messages) == 0 {
		return Result{Action: ModeOff}
	}
	res := g.detector.CheckMessages(in.Messages)
	if !res.Detected {
		return Result{Action: ModeOff}
	}
	return Result{
		Action: mode,
		Findings: []Finding{{
			Rule:     g.Name(),
			Severity: res.Severity,
			Count:    1,
			Sample:   maskSample(res.Input),
		}},
	}
}

type dlpGuardrail struct {
	matcher *DLPMatcher
}

func (g *dlpGuardrail) Name() string { return "pii_dlp" }
func (g *dlpGuardrail) Hook() string { return "pii_regex" }

func (g *dlpGuardrail) Run(in *Input, mode Mode) Result {
	if in == nil || len(in.Messages) == 0 {
		return Result{Action: ModeOff}
	}
	findings := make([]Finding, 0)
	for _, msg := range in.Messages {
		content, ok := msg["content"].(string)
		if !ok || content == "" {
			continue
		}
		for _, hit := range g.matcher.DetectAdvanced(content) {
			findings = append(findings, Finding{
				Rule:     g.Name() + ":" + hit.Type,
				Severity: "high",
				Count:    1,
				Sample:   maskSample(hit.Type),
			})
		}
	}
	if len(findings) == 0 {
		return Result{Action: ModeOff}
	}
	if mode == ModeMask {
		g.matcher.MaskMessagesAdvanced(in.Messages)
	}
	return Result{Action: mode, Findings: findings}
}

type responseGuardrail struct {
	matcher *DLPMatcher
}

func (g *responseGuardrail) Name() string { return "response_pii" }
func (g *responseGuardrail) Hook() string { return "pii_regex" }

func (g *responseGuardrail) Run(in *Input, mode Mode) Result {
	if in == nil || in.Response == "" {
		return Result{Action: ModeOff}
	}
	findings := make([]Finding, 0)
	for _, hit := range g.matcher.DetectAdvanced(in.Response) {
		findings = append(findings, Finding{
			Rule:     g.Name() + ":" + hit.Type,
			Severity: "high",
			Count:    1,
			Sample:   maskSample(hit.Type),
		})
	}
	if len(findings) == 0 {
		return Result{Action: ModeOff}
	}
	// 响应侧第一版只记录，不改写上游返回内容。
	return Result{Action: ModeWarn, Findings: findings}
}
