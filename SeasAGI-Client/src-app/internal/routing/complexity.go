package routing

import (
	"strings"
	"unicode/utf8"
)

// Complexity tiers for tiered combos (strategy="tiered"). These are the
// deterministic predecessor of the RouterLite learned classifier: same
// policy surface (abstention, tool floor, session locking lives in the
// resolver), swappable implementation.
const (
	ComplexitySimple  = "simple"
	ComplexityMedium  = "medium"
	ComplexityComplex = "complex"
)

// ComplexityResult is the outcome of classifying one request. Tier is empty
// when the classifier abstains (too little signal); callers then keep the
// default route and must not lock the session to a tier.
type ComplexityResult struct {
	Tier    string
	Score   float64
	Reasons []string
}

// ClassifyComplexity scores a request from its shape and content. Pure
// function, no IO, sub-millisecond. Signals: text volume, code blocks,
// scenario and RequiredIQ from intent detection, math tags, tool count and
// structured-output requirements (the last two are supplied by the gateway,
// which sees the raw body; intent detection alone passes 0/false).
//
// Hard rules (RouterLite design §7.4, confirmed): a request carrying tools
// or a structured-output requirement never lands in the simple tier — weak
// models fail those silently. A near-empty first message abstains instead
// of guessing.
func ClassifyComplexity(messages []map[string]any, intent *IntentContext, toolCount int, structuredOutput bool) ComplexityResult {
	res := ComplexityResult{Score: 0.5}
	if len(messages) == 0 {
		return res
	}
	text, _, hasToolCalls := messageScanText(messages)
	// Lengths are rune counts: byte length would triple-count CJK text.
	// The length signals measure the conversation, not the system
	// prompt: a large system prompt alone must not push a trivial
	// ask into the complex tier, so system-role text is excluded
	// here (the full scan above still serves the code-block and
	// intent signals). The last-user length goes through the same
	// array-aware extraction as the scan — multimodal messages
	// carry their text in content parts, not a plain string.
	totalLen := 0
	for _, msg := range messages {
		if role, _ := msg["role"].(string); role == "system" {
			continue
		}
		totalLen += utf8.RuneCountInString(messageContentText(msg))
	}
	lastUserLen := 0
	for i := len(messages) - 1; i >= 0; i-- {
		if role, _ := messages[i]["role"].(string); role == "user" {
			lastUserLen = utf8.RuneCountInString(messageContentText(messages[i]))
			break
		}
	}
	if hasToolCalls && toolCount == 0 {
		toolCount = 1
	}

	// Abstain on near-empty input ("继续", "ok", "报错了"): no signal worth
	// locking a session on.
	if lastUserLen < 8 && totalLen < 40 {
		res.Reasons = append(res.Reasons, "too little content to judge; abstained")
		return res
	}

	switch {
	case totalLen > 4000:
		res.Score += 0.30
		res.Reasons = append(res.Reasons, "long request (>4000 chars)")
	case totalLen > 1500:
		res.Score += 0.15
		res.Reasons = append(res.Reasons, "long request (>1500 chars)")
	}
	// The short-request discount and the low-IQ discount are the same
	// signal counted twice; apply only the stronger one (in the intent
	// switch below).
	shortDiscount := 0.0
	if lastUserLen < 120 && totalLen < 300 {
		shortDiscount = 0.25
		res.Reasons = append(res.Reasons, "short request")
	}
	if strings.Contains(text, "```") {
		res.Score += 0.15
		res.Reasons = append(res.Reasons, "contains code block")
	}
	if intent != nil {
		switch intent.RequiredIQ {
		case "high":
			res.Score += 0.30
			res.Reasons = append(res.Reasons, "intent requires high IQ")
		case "low":
			if shortDiscount == 0 {
				res.Score -= 0.20
			}
			res.Reasons = append(res.Reasons, "intent is low IQ casual")
		}
		switch intent.Scenario {
		case "code_logic", "research_audit":
			res.Score += 0.15
			res.Reasons = append(res.Reasons, "scenario "+intent.Scenario)
		}
		for _, tag := range intent.Tags {
			if tag == "math" {
				res.Score += 0.15
				res.Reasons = append(res.Reasons, "math/reasoning content")
			}
		}
	}
	if len(messages) > 6 {
		res.Score += 0.10
		res.Reasons = append(res.Reasons, "long conversation history")
	}
	res.Score -= shortDiscount

	// Tool / structured-output floor: never simple.
	if toolCount > 0 {
		if res.Score < 0.45 {
			res.Score = 0.45
		}
		res.Reasons = append(res.Reasons, "tool calls present; simple tier barred")
	}
	if structuredOutput {
		if res.Score < 0.45 {
			res.Score = 0.45
		}
		res.Reasons = append(res.Reasons, "structured output required; simple tier barred")
	}

	switch {
	case res.Score >= 0.65:
		res.Tier = ComplexityComplex
	case res.Score <= 0.35:
		res.Tier = ComplexitySimple
	default:
		res.Tier = ComplexityMedium
	}
	return res
}

// messageContentText extracts a single message's text the same
// way messageScanText does: a plain string content, or the text
// parts of an array (multimodal) content.
func messageContentText(msg map[string]any) string {
	if content, ok := msg["content"].(string); ok {
		return content
	}
	arr, ok := msg["content"].([]interface{})
	if !ok {
		return ""
	}
	var b strings.Builder
	for _, item := range arr {
		if m, ok := item.(map[string]interface{}); ok {
			if t, ok := m["text"].(string); ok {
				b.WriteString(t)
				b.WriteString(" ")
			}
		}
	}
	return b.String()
}
