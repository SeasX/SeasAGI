package routing

import (
	"strings"
	"testing"
)

func userMsg(text string) []map[string]any {
	return []map[string]any{{"role": "user", "content": text}}
}

func TestClassifyComplexitySimple(t *testing.T) {
	msgs := userMsg("what's the weather like today?")
	intent := DetectIntent(msgs)
	res := ClassifyComplexity(msgs, intent, 0, false)
	if res.Tier != ComplexitySimple {
		t.Fatalf("tier = %q (score %.2f, reasons %v), want simple", res.Tier, res.Score, res.Reasons)
	}
}

func TestClassifyComplexityComplexCode(t *testing.T) {
	msgs := userMsg("Please design a distributed architecture for this service and optimize the concurrent processing path. ```go\nfunc main() {}\n``` It needs to be scalable and thorough.")
	intent := DetectIntent(msgs)
	res := ClassifyComplexity(msgs, intent, 0, false)
	if res.Tier != ComplexityComplex {
		t.Fatalf("tier = %q (score %.2f, reasons %v), want complex", res.Tier, res.Score, res.Reasons)
	}
}

func TestClassifyComplexityMediumDefault(t *testing.T) {
	msgs := userMsg("I need to reschedule the workshop, notify all the participants, and update the agenda document with the new times for each session.")
	intent := DetectIntent(msgs)
	res := ClassifyComplexity(msgs, intent, 0, false)
	if res.Tier != ComplexityMedium {
		t.Fatalf("tier = %q (score %.2f), want medium", res.Tier, res.Score)
	}
}

func TestClassifyComplexityAbstainsOnNearEmpty(t *testing.T) {
	for _, text := range []string{"继续", "ok", "报错了"} {
		msgs := userMsg(text)
		res := ClassifyComplexity(msgs, DetectIntent(msgs), 0, false)
		if res.Tier != "" {
			t.Fatalf("%q: tier = %q, want abstain", text, res.Tier)
		}
	}
}

func TestClassifyComplexityToolFloor(t *testing.T) {
	msgs := userMsg("hi")
	res := ClassifyComplexity(msgs, DetectIntent(msgs), 3, false)
	if res.Tier == ComplexitySimple {
		t.Fatalf("tool-carrying request landed in simple tier (score %.2f)", res.Score)
	}
	res = ClassifyComplexity(msgs, DetectIntent(msgs), 0, true)
	if res.Tier == ComplexitySimple {
		t.Fatalf("structured-output request landed in simple tier (score %.2f)", res.Score)
	}
}

func TestClassifyComplexityLongContext(t *testing.T) {
	msgs := userMsg("Summarize this document: " + strings.Repeat("lorem ipsum dolor sit amet ", 200))
	res := ClassifyComplexity(msgs, DetectIntent(msgs), 0, false)
	if res.Tier != ComplexityComplex {
		t.Fatalf("tier = %q (score %.2f), want complex for very long input", res.Tier, res.Score)
	}
}
