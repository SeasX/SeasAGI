package security

import "testing"

// DetectEntities should return nil for empty input, avoiding pointless regex work on an empty string.
func TestDetectEntitiesEmptyInput(t *testing.T) {
	if got := DetectEntities(""); got != nil {
		t.Fatalf("DetectEntities(empty) = %+v, want nil", got)
	}
}

// idCNChecksumValid edge cases: wrong length, non-digit body, uppercase X, and wrong check digit.
func TestIDCNChecksumValidEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"长度不符", "", false},
		{"正文含非数字", "11010A19491231002X", false},
		{"大写 X 合法", "11010519491231002X", true},
		{"小写 x 合法", "11010519491231002x", true},
		{"校验位错误", "110105194912310021", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := idCNChecksumValid(tc.in); got != tc.want {
				t.Errorf("idCNChecksumValid(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

// luhnValid edge cases: too short/too long, leading zero, non-digit, and all-same digits.
func TestLuhnValidEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"过短", "4111111111", false},
		{"过长", "12345678901234567890", false},
		{"首位为 0", "0111111111111111", false},
		{"含非数字", "4111a11111111111", false},
		{"全相同数字", "1111111111111111", false},
		{"合法卡号", "4111111111111111", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := luhnValid(tc.in); got != tc.want {
				t.Errorf("luhnValid(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

// maskedReplacement fallback branches: unknown labels and values of incomplete length.
func TestMaskedReplacementFallbacks(t *testing.T) {
	cases := []struct {
		label string
		value string
		want  string
	}{
		{"unknown_label", "value", "[REDACTED]"},
		{LabelCreditCard, "12", "[CREDIT_CARD]"},
		{LabelPhoneCN, "123", "[PHONE]"},
		{LabelIDCN, "12345", "[ID]"},
	}
	for _, tc := range cases {
		if got := maskedReplacement(tc.label, tc.value); got != tc.want {
			t.Errorf("maskedReplacement(%q, %q) = %q, want %q", tc.label, tc.value, got, tc.want)
		}
	}
}

func TestResolveOverlapsEmptyInput(t *testing.T) {
	if got := resolveOverlaps(nil); got != nil {
		t.Fatalf("resolveOverlaps(nil) = %+v, want nil", got)
	}
}

// With the same start and same length, keep by entity priority (id > card > phone > unknown label).
func TestResolveOverlapsPriorityTieBreak(t *testing.T) {
	cands := []Entity{
		{Label: "unknown", Start: 0, End: 5},
		{Label: LabelPhoneCN, Start: 0, End: 5},
		{Label: LabelIDCN, Start: 0, End: 5},
		{Label: LabelCreditCard, Start: 0, End: 5},
	}
	got := resolveOverlaps(cands)
	if len(got) != 1 || got[0].Label != LabelIDCN {
		t.Fatalf("期望仅保留最高优先级的 ID 实体, got %+v", got)
	}
}

// Candidates overlapping an accepted span should be dropped; non-overlapping ones are kept.
func TestResolveOverlapsDropsOverlap(t *testing.T) {
	got := resolveOverlaps([]Entity{
		{Label: LabelCreditCard, Start: 0, End: 10},
		{Label: LabelPhoneCN, Start: 5, End: 8},
		{Label: LabelIDCN, Start: 12, End: 20},
	})
	if len(got) != 2 {
		t.Fatalf("期望保留 2 个不重叠实体, got %+v", got)
	}
	if got[0].Label != LabelCreditCard || got[1].Label != LabelIDCN {
		t.Fatalf("保留结果顺序/标签错误: %+v", got)
	}
}
