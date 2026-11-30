package rtk

import (
	"strings"
	"testing"
)

// gitStatusSample 构造 git status 输出样本，长度超过 200 字符以进入过滤流程。
func gitStatusSample() string {
	lines := []string{"M  cmd/main.go", "A  internal/util.go", "D  old/legacy.go"}
	for i := 0; len(strings.Join(lines, "\n")) < 240; i++ {
		lines = append(lines, "M  extra/file"+itoa(i)+".go")
	}
	return strings.Join(lines, "\n")
}

// grepSample 构造 grep 结果样本。
func grepSample() string {
	lines := []string{
		"src/pkg/alpha.go:10: func alpha() { return }",
		"src/pkg/beta.go:22: func beta() { return }",
		"src/pkg/gamma.go:31: func gamma() { return }",
		"src/pkg/delta.go:47: func delta() { return }",
	}
	for i := 0; len(strings.Join(lines, "\n")) < 240; i++ {
		lines = append(lines, "src/pkg/extra"+itoa(i)+".go:1: extra")
	}
	return strings.Join(lines, "\n")
}

// findSample 构造 find/ls 路径列表样本。
func findSample() string {
	lines := []string{
		"src/pkg/alpha_long_name.go",
		"src/pkg/beta_long_name.go",
		"src/pkg/gamma_long_name.go",
		"src/pkg/delta_long_name.go",
	}
	for i := 0; len(strings.Join(lines, "\n")) < 240; i++ {
		lines = append(lines, "src/pkg/pad_file_"+itoa(i)+".go")
	}
	return strings.Join(lines, "\n")
}

// readNumberedSample 构造带行号的读取输出样本。
func readNumberedSample() string {
	lines := []string{
		"1  " + strings.Repeat("a", 60),
		"2  " + strings.Repeat("b", 60),
		"3  " + strings.Repeat("c", 60),
		"4  " + strings.Repeat("d", 60),
	}
	return strings.Join(lines, "\n")
}

// searchListSample 构造搜索列表样本（含冒号，避免被识别为 grep/find）。
func searchListSample() string {
	lines := []string{
		"match: src/pkg/alpha_long_name.ts",
		"match: src/pkg/beta_long_name.ts",
		"match: src/pkg/gamma_long_name.ts",
	}
	for i := 0; len(strings.Join(lines, "\n")) < 240; i++ {
		lines = append(lines, "match: src/pkg/pad_"+itoa(i)+".ts")
	}
	return strings.Join(lines, "\n")
}

// dedupLogSample 构造含连续重复行的大日志样本。
func dedupLogSample() string {
	var lines []string
	for i := 0; i < 80; i++ {
		for j := 0; j < 3; j++ {
			lines = append(lines, "2026-09-30 10:00:00 ERROR connection refused")
		}
	}
	return strings.Join(lines, "\n")
}

// smartTruncateSample 构造超过 300 行且无重复的大文本样本。
func smartTruncateSample() string {
	lines := make([]string, 0, 320)
	for i := 0; i < 320; i++ {
		lines = append(lines, "entry-"+itoa(i)+" value")
	}
	return strings.Join(lines, "\n")
}

// TestDetectOutputTypeSearchList 覆盖搜索列表类型识别分支。
func TestDetectOutputTypeSearchList(t *testing.T) {
	if got := DetectOutputType(searchListSample()); got != TypeSearchList {
		t.Fatalf("want %s, got %s", TypeSearchList, got)
	}
}

// TestPipelineApplyFilterBranches 覆盖 Process 按识别类型分派到各过滤器的分支。
func TestPipelineApplyFilterBranches(t *testing.T) {
	p := NewPipeline(true, 8000)
	cases := []struct {
		name    string
		content string
		typ     OutputType
		want    func(string) string
	}{
		{"git-status", gitStatusSample(), TypeGitStatus, func(s string) string { return FilterGitStatus(s, 8000) }},
		{"grep", grepSample(), TypeGrep, func(s string) string { return FilterGrep(s, 8000) }},
		{"find", findSample(), TypeFind, func(s string) string { return FilterPath(s, 8000) }},
		{"read-numbered", readNumberedSample(), TypeReadNumbered, func(s string) string { return FilterSmartTruncate(s, 8000) }},
		{"search-list", searchListSample(), TypeSearchList, func(s string) string { return FilterPath(s, 8000) }},
		{"dedup-log", dedupLogSample(), TypeDedupLog, func(s string) string { return FilterDedupLog(s, 8000) }},
		{"smart-truncate", smartTruncateSample(), TypeSmartTruncate, func(s string) string { return FilterSmartTruncate(s, 8000) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DetectOutputType(tc.content); got != tc.typ {
				t.Fatalf("detect: want %s, got %s", tc.typ, got)
			}
			if got, want := p.Process(tc.content), tc.want(tc.content); got != want {
				t.Errorf("Process output mismatch for %s:\n got: %q\nwant: %q", tc.name, got, want)
			}
		})
	}
}

// TestCavemanInjectInvalidStyleFallback 覆盖 Inject 遇到非法样式时回退到 concise 的分支。
func TestCavemanInjectInvalidStyleFallback(t *testing.T) {
	ci := &CavemanInjector{Enabled: true, Style: CavemanStyle("bogus")}
	msgs := []map[string]any{{"role": "system", "content": "base"}}
	got := ci.Inject(msgs)
	want := "base\n\n" + cavemanPrompts[CavemanStyleConcise]
	if got[0]["content"] != want {
		t.Fatalf("content = %q, want %q", got[0]["content"], want)
	}
}

// TestCavemanGetPrompt 覆盖 GetPrompt 的合法与非法样式分支。
func TestCavemanGetPrompt(t *testing.T) {
	ci := &CavemanInjector{Style: CavemanStyleBrief}
	if got := ci.GetPrompt(); got != cavemanPrompts[CavemanStyleBrief] {
		t.Errorf("valid style prompt = %q, want %q", got, cavemanPrompts[CavemanStyleBrief])
	}
	bad := &CavemanInjector{Style: CavemanStyle("bogus")}
	if got := bad.GetPrompt(); got != cavemanPrompts[CavemanStyleConcise] {
		t.Errorf("invalid style should fall back to concise, got %q", got)
	}
}

// TestCavemanSetStyleValid 覆盖 SetStyle 接受合法样式的分支。
func TestCavemanSetStyleValid(t *testing.T) {
	ci := NewCavemanInjector(true, "concise")
	ci.SetStyle("terse")
	if ci.Style != CavemanStyleTerse {
		t.Fatalf("style = %s, want %s", ci.Style, CavemanStyleTerse)
	}
}

// TestFormatCavemanStatus 覆盖状态格式化的关闭、截断与非法样式回退分支。
func TestFormatCavemanStatus(t *testing.T) {
	if got := FormatCavemanStatus(false, CavemanStyleConcise); got != "caveman: off" {
		t.Errorf("disabled status = %q, want %q", got, "caveman: off")
	}
	got := FormatCavemanStatus(true, CavemanStyleBrief)
	if !strings.HasPrefix(got, "caveman: brief — ") || !strings.HasSuffix(got, "...") {
		t.Errorf("long prompt should be truncated, got %q", got)
	}
	bad := FormatCavemanStatus(true, CavemanStyle("bogus"))
	if !strings.Contains(bad, "bogus") || !strings.Contains(bad, "Be concise") {
		t.Errorf("invalid style should fall back to concise prompt, got %q", bad)
	}
}

// TestFilterDedupLogEmptyLines 覆盖去重日志中保留空行的分支。
func TestFilterDedupLogEmptyLines(t *testing.T) {
	got := FilterDedupLog("\nA\nA\nA", 8000)
	want := "\nA\n... (2 repeated lines) ..."
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestFilterPathEdgeCases 覆盖单行、空行跳过与无公共前缀分支。
func TestFilterPathEdgeCases(t *testing.T) {
	if got := FilterPath("only.go", 8000); got != "only.go" {
		t.Errorf("single line should pass through, got %q", got)
	}
	if got := FilterPath("/a/b.go\n\n/a/c.go", 8000); got != "/a/b.go\n/a/c.go" {
		t.Errorf("blank lines should be skipped, got %q", got)
	}
	if got := FilterPath("/x/a.go\n/y/b.go", 8000); got != "/x/a.go\n/y/b.go" {
		t.Errorf("no common prefix should keep paths unchanged, got %q", got)
	}
}

// TestFindCommonPrefixEmpty 覆盖空输入分支。
func TestFindCommonPrefixEmpty(t *testing.T) {
	if got := findCommonPrefix(nil); got != "" {
		t.Errorf("empty input prefix = %q, want empty", got)
	}
}

// TestApplyPipelineToMessagesTypedBlocks 覆盖 []map[string]any 内容块以及非 text 块、Gemini 非对象响应的分支。
func TestApplyPipelineToMessagesTypedBlocks(t *testing.T) {
	p := NewPipeline(true, 1000)
	original := bigToolOutput()

	// 消息 content 为 []map[string]any 类型。
	typedMsgs := []map[string]any{
		{"role": "user", "content": []map[string]any{
			{"type": "tool_result", "content": original},
		}},
	}
	ApplyPipelineToMessages(typedMsgs, p)
	typedBlocks := typedMsgs[0]["content"].([]map[string]any)
	if got := typedBlocks[0]["content"].(string); len(got) >= len(original) {
		t.Errorf("typed tool_result should be compressed: got %d chars, want < %d", len(got), len(original))
	}

	// tool_result 内部为 []map[string]any，其中包含非 text 块（应保持不变）。
	nestedMsgs := []map[string]any{
		{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "content": []map[string]any{
				{"type": "text", "text": original},
				{"type": "image", "text": "keep"},
			}},
		}},
	}
	ApplyPipelineToMessages(nestedMsgs, p)
	nested := nestedMsgs[0]["content"].([]any)[0].(map[string]any)["content"].([]map[string]any)
	if got := nested[0]["text"].(string); len(got) >= len(original) {
		t.Errorf("nested text block should be compressed: got %d chars, want < %d", len(got), len(original))
	}
	if nested[1]["text"] != "keep" {
		t.Error("non-text block must be preserved")
	}

	// Gemini functionResponse 的 response 不是对象时应原样保留。
	geminiMsgs := []map[string]any{
		{"role": "user", "content": []any{
			map[string]any{"functionResponse": map[string]any{"response": "raw string"}},
		}},
	}
	ApplyPipelineToMessages(geminiMsgs, p)
	fr := geminiMsgs[0]["content"].([]any)[0].(map[string]any)["functionResponse"].(map[string]any)
	if fr["response"] != "raw string" {
		t.Errorf("non-object response must be preserved, got %v", fr["response"])
	}
}
