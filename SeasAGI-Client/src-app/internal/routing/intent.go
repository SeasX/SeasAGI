package routing

import (
	"strings"
)

// IntentContext is the unified intent representation of the intent coordination engine (v0.2.0, scenario + attribute matrix).
// ponytail: v0.2.0-lite is produced directly by pure heuristics (<1ms); the planned go-llama embedded
// model Slow Path is deferred until the heuristics produce observed misroutes, and this structure is the
// shared contract for both.
type IntentContext struct {
	TaskType      string   `json:"task_type"`      // Compatible with existing task_detect results
	Scenario      string   `json:"scenario"`       // code_logic / image_gen / research_audit / data_extract / creative / casual
	RequiredIQ    string   `json:"required_iq"`    // high / balanced / low
	SecurityLevel string   `json:"security_level"` // public / sensitive (sensitive forces local_only)
	Tags          []string `json:"tags,omitempty"` // math / react / sql / svg, etc.
	Confidence    float64  `json:"confidence"`     // Heuristic hit confidence 0.0-1.0
	// Complexity is the request difficulty tier for tiered combos:
	// simple / medium / complex, or "" when the classifier abstained.
	Complexity        string   `json:"complexity,omitempty"`
	ComplexityScore   float64  `json:"complexity_score,omitempty"`
	ComplexityReasons []string `json:"complexity_reasons,omitempty"`
	// SessionKey is supplied by the gateway so the resolver can lock a
	// tier decision to the session. Never serialized.
	SessionKey string `json:"-"`
}

// scenarioRules are ordered by priority: first hit wins (image_gen > code_logic > research > extract > creative).
var scenarioRules = []struct {
	scenario string
	keywords []string
}{
	{"image_gen", []string{"draw ", "draw a", "painting", "generate an image", "image of", "picture of", "illustration", "poster", "logo for", "midjourney", "stable diffusion", "dall-e", "画一", "画个", "画只", "生成一张图", "生成图片", "帮我画"}},
	{"code_logic", []string{"write a function", "write a class", "refactor", "debug", "compile error", "stack trace", "unit test", "implement", "code review", "endpoint", "algorithm", "regex", "in go", "in python", "in rust", "typescript", "javascript", "sql query", "deploy", "docker", "写代码", "写一个函数", "实现一个", "修复", "报错", "重构"}},
	{"research_audit", []string{"summarize", "summary of", "analyze this", "audit", "literature", "citation", "review this", "research", "compare the", "总结", "分析一下", "检索", "审阅"}},
	{"data_extract", []string{"extract", "convert to json", "convert to csv", "parse the", "tabulate", "提取", "转成", "导出为"}},
	{"creative", []string{"poem", "poetry", "story", "novel", "song", "lyrics", "screenplay", "write a blog", "slogan", "写诗", "写一首", "小说", "歌词", "文案"}},
}

var highIQSignals = []string{"high-performance", "optimize", "parallel", "concurrent", "thorough", "complex", "architecture", "derive", "prove", "scalable", "分布式", "高并发", "性能优化"}

var sensitiveSignals = []string{"api key", "apikey", "password", "passwd", "private key", "begin rsa", "begin openssh", "bearer ", "ssn", "credit card", "身份证", "密码", "密钥", "口令", "私钥"}

var tagRules = []struct {
	tag      string
	keywords []string
}{
	{"math", []string{"prove", "equation", "integral", "derivative", "calculate the", "数学", "推导", "证明"}},
	{"react", []string{"react"}},
	{"sql", []string{"sql"}},
	{"svg", []string{"svg"}},
}

// DetectIntent extracts scenario-based intent from message text (Fast Path, pure heuristics).
func DetectIntent(messages []map[string]interface{}) *IntentContext {
	intent := &IntentContext{
		TaskType:      DetectTaskType(messages),
		Scenario:      "casual",
		RequiredIQ:    "balanced",
		SecurityLevel: "public",
		Confidence:    0.5,
	}
	if len(messages) == 0 {
		return intent
	}

	text, _, _ := messageScanText(messages)
	content := strings.ToLower(text)

	// Scenario recognition: first hit wins
	for _, rule := range scenarioRules {
		hits := 0
		for _, kw := range rule.keywords {
			if strings.Contains(content, kw) {
				hits++
			}
		}
		if hits > 0 {
			intent.Scenario = rule.scenario
			intent.Confidence = 0.6 + float64(hits-1)*0.1
			if intent.Confidence > 0.9 {
				intent.Confidence = 0.9
			}
			break
		}
	}

	// IQ requirement: complex coding/reasoning signals or a very long prompt → high; short casual chat → low
	hasHighIQSignal := false
	for _, kw := range highIQSignals {
		if strings.Contains(content, kw) {
			hasHighIQSignal = true
			break
		}
	}
	switch {
	case (intent.Scenario == "code_logic" || intent.Scenario == "research_audit") && (hasHighIQSignal || len(content) > 600):
		intent.RequiredIQ = "high"
	case intent.Scenario == "casual" && len(content) < 120:
		intent.RequiredIQ = "low"
	}

	// Security level: sensitive credential/PII signals → sensitive (the routing layer forces local_only)
	for _, kw := range sensitiveSignals {
		if strings.Contains(content, kw) {
			intent.SecurityLevel = "sensitive"
			break
		}
	}

	// Dynamic tags
	for _, rule := range tagRules {
		for _, kw := range rule.keywords {
			if strings.Contains(content, kw) {
				intent.Tags = append(intent.Tags, rule.tag)
				break
			}
		}
	}

	// Complexity tier (messages-only pass; the gateway refines it with the
	// raw body's tool count / structured-output flag before routing).
	// ON-3 (2026-12-18): classified AFTER tags are filled — the
	// classifier reads the "math" tag for its +0.15 signal, and calling
	// it before the tag pass made that signal permanently dead on the
	// main path.
	cx := ClassifyComplexity(messages, intent, 0, false)
	intent.Complexity = cx.Tier
	intent.ComplexityScore = cx.Score
	intent.ComplexityReasons = cx.Reasons

	return intent
}
