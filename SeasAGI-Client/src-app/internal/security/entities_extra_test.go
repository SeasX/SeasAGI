package security

import "testing"

// DetectEntities 空输入应返回 nil，避免对空串跑无谓的正则。
func TestDetectEntitiesEmptyInput(t *testing.T) {
	if got := DetectEntities(""); got != nil {
		t.Fatalf("DetectEntities(empty) = %+v, want nil", got)
	}
}

// idCNChecksumValid 的边界：长度不符、正文非数字、大小写 X、校验位错误。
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

// luhnValid 的边界：过短/过长、首位为 0、含非数字、全相同数字。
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

// maskedReplacement 的兜底分支：未知标签与非完整长度的值。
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

// 相同起点、相同长度时按实体优先级保留（id > card > phone > 未知标签）。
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

// 与已接受区间重叠的候选应被丢弃，不重叠的保留。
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
