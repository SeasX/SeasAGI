package gateway

import (
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/security"
)

// securityGuard 在网关主链路上执行内容治理：
//   - pre_call：提示注入检测、PII/DLP 脱敏
//   - post_call：响应侧 PII 检测（只记录，不改写响应）
//   - 对外错误脱敏：剥离文件路径、堆栈、内网主机等内部信息
//
// 规则通过 security.Engine 注册表执行，支持 off/warn/mask/block 四种模式，
// 命中结果进入内存环形缓冲，供设置页查看最近命中。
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

// injectionFinding 是提示注入检测结果的精简视图。
type injectionFinding struct {
	Detected bool
	Severity string
	Pattern  string
	// Block 为 true 表示该请求应按策略阻断（override 优先于旧配置）。
	Block bool
}

// policyMap 把 SecurityConfig 映射为 规则 → 模式。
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

// governRequestBody 对原始请求体执行 pre_call 治理：先做注入检测，
// 再按策略对 messages 做 PII/DLP 脱敏（原地改写）。返回注入检测结果与脱敏命中数。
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
		case strings.HasPrefix(f.Rule, "injection"):
			finding.Detected = true
			finding.Severity = f.Severity
			finding.Pattern = f.Sample
			finding.Block = f.Mode == security.ModeBlock
		case strings.HasPrefix(f.Rule, "pii_dlp"):
			maskedHits++
		}
	}
	return finding, maskedHits
}

// governResponse 对已回写的响应体执行 post_call 检测。只记录命中，不改变响应。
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

// RecentHits 返回最近命中记录。
func (g *securityGuard) RecentHits(limit int) []security.Finding {
	if g == nil {
		return nil
	}
	return g.engine.RecentHits(limit)
}

// GuardrailHits 返回最近的内容治理命中记录（供热加载的 UI 展示）。
func (s *Service) GuardrailHits(limit int) []security.Finding {
	if s == nil || s.security == nil {
		return nil
	}
	return s.security.RecentHits(limit)
}

// sanitizeError 按配置对外部错误信息脱敏；未开启时原样返回。
func (g *securityGuard) sanitizeError(cfg config.SecurityConfig, msg string) string {
	if g == nil || !cfg.ErrorSanitizeEnabled || msg == "" {
		return msg
	}
	return g.sanitizer.Sanitize(msg)
}

// sanitizeClientError 使用当前安全配置对将要返回给客户端的错误信息脱敏。
func (s *Service) sanitizeClientError(msg string) string {
	if s == nil || s.security == nil {
		return msg
	}
	return s.security.sanitizeError(s.configSvc.GetSecurityConfig(), msg)
}
