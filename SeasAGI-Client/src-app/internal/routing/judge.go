package routing

import "strings"

// Judgment is the typed result of one routing judgment pass over a
// request. It names the four judgment points the routing chain actually
// consults — task type, complexity, tool-call involvement, and session
// stickiness — so that any judge implementation (rules today, a small
// local model later, a large model as the last resort) returns the same
// shape and can be swapped without touching the consumers.
//
// This is the landing spot the RouterLite design calls for: inventory the
// judgment points first, define the interface, ship rules first.
type Judgment struct {
	TaskType   string  `json:"task_type"`  // chat / code / vision / tools / ... (DetectTaskType vocabulary)
	Scenario   string  `json:"scenario"`   // code_logic / image_gen / research_audit / data_extract / creative / casual
	Complexity string  `json:"complexity"` // high / balanced / low
	ToolCalls  bool    `json:"tool_calls"` // the request involves tool / function calls
	Sticky     bool    `json:"sticky"`     // a continuing session: keep it on one channel so results stay reproducible
	Confidence float64 `json:"confidence"` // 0..1, the producing judge's own estimate
	Source     string  `json:"source"`     // name of the judge that produced this judgment
}

// Judge produces a Judgment for one request. Implementations must be
// cheap and side-effect free: the chain may call several per request.
type Judge interface {
	Name() string
	Judge(messages []map[string]interface{}) Judgment
}

// RulesJudge is the rules-first judge: it wraps the existing heuristic
// intent detection (DetectIntent / DetectTaskType) unchanged.
type RulesJudge struct{}

func (RulesJudge) Name() string { return "rules" }

func (RulesJudge) Judge(messages []map[string]interface{}) Judgment {
	intent := DetectIntent(messages)
	_, _, hasToolCalls := messageScanText(messages)
	return Judgment{
		TaskType:   intent.TaskType,
		Scenario:   intent.Scenario,
		Complexity: intent.RequiredIQ,
		ToolCalls:  hasToolCalls || intent.TaskType == "tools",
		// A session with history is a continuing conversation: pinning it
		// to one channel keeps results reproducible and auditable.
		Sticky:     len(messages) > 2,
		Confidence: intent.Confidence,
		Source:     "rules",
	}
}

// JudgeChain tries judges in order and returns the first judgment whose
// confidence meets the threshold; when none qualifies it returns the
// most confident judgment seen, so a chain always answers. This is the
// escalation shape of the decision-model pattern: cheap judges first,
// heavier judges only when the cheap ones are unsure.
type JudgeChain struct {
	Judges    []Judge
	Threshold float64 // 0..1; 0 means "first judge always wins"
}

func (c JudgeChain) Name() string {
	names := make([]string, 0, len(c.Judges))
	for _, j := range c.Judges {
		names = append(names, j.Name())
	}
	return "chain(" + strings.Join(names, ",") + ")"
}

func (c JudgeChain) Judge(messages []map[string]interface{}) Judgment {
	var best *Judgment
	for _, j := range c.Judges {
		got := j.Judge(messages)
		if got.Confidence >= c.Threshold {
			return got
		}
		if best == nil || got.Confidence > best.Confidence {
			cp := got
			best = &cp
		}
	}
	if best != nil {
		return *best
	}
	return Judgment{TaskType: "chat", Scenario: "casual", Complexity: "balanced", Confidence: 0, Source: "none"}
}

// DefaultJudge is the judgment entry point consumers should use: the
// rules judge behind the chain interface, so a learned judge can be
// inserted later without changing call sites.
func DefaultJudge() Judge {
	return JudgeChain{Judges: []Judge{RulesJudge{}}, Threshold: 0}
}
