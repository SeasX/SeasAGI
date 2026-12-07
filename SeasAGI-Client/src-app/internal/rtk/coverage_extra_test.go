package rtk

import (
	"strings"
	"testing"
)

// gitStatusSample builds a git status output sample longer than 200 characters to enter the filtering flow.
func gitStatusSample() string {
	lines := []string{"M  cmd/main.go", "A  internal/util.go", "D  old/legacy.go"}
	for i := 0; len(strings.Join(lines, "\n")) < 240; i++ {
		lines = append(lines, "M  extra/file"+itoa(i)+".go")
	}
	return strings.Join(lines, "\n")
}

// grepSample builds a grep result sample.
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

// findSample builds a find/ls path list sample.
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

// readNumberedSample builds a read output sample with line numbers.
func readNumberedSample() string {
	lines := []string{
		"1  " + strings.Repeat("a", 60),
		"2  " + strings.Repeat("b", 60),
		"3  " + strings.Repeat("c", 60),
		"4  " + strings.Repeat("d", 60),
	}
	return strings.Join(lines, "\n")
}

// searchListSample builds a search list sample (with colons, to avoid being detected as grep/find).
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

// dedupLogSample builds a large log sample with consecutive duplicate lines.
func dedupLogSample() string {
	var lines []string
	for i := 0; i < 80; i++ {
		for j := 0; j < 3; j++ {
			lines = append(lines, "2026-09-30 10:00:00 ERROR connection refused")
		}
	}
	return strings.Join(lines, "\n")
}

// smartTruncateSample builds a large text sample with more than 300 lines and no duplicates.
func smartTruncateSample() string {
	lines := make([]string, 0, 320)
	for i := 0; i < 320; i++ {
		lines = append(lines, "entry-"+itoa(i)+" value")
	}
	return strings.Join(lines, "\n")
}

// TestDetectOutputTypeSearchList covers the search list type detection branch.
func TestDetectOutputTypeSearchList(t *testing.T) {
	if got := DetectOutputType(searchListSample()); got != TypeSearchList {
		t.Fatalf("want %s, got %s", TypeSearchList, got)
	}
}

// TestPipelineApplyFilterBranches covers the branches where Process dispatches to each filter by detected type.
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

// TestCavemanInjectInvalidStyleFallback covers the branch that falls back to concise when Inject encounters an invalid style.
func TestCavemanInjectInvalidStyleFallback(t *testing.T) {
	ci := &CavemanInjector{Enabled: true, Style: CavemanStyle("bogus")}
	msgs := []map[string]any{{"role": "system", "content": "base"}}
	got := ci.Inject(msgs)
	want := "base\n\n" + cavemanPrompts[CavemanStyleConcise]
	if got[0]["content"] != want {
		t.Fatalf("content = %q, want %q", got[0]["content"], want)
	}
}

// TestCavemanGetPrompt covers the valid and invalid style branches of GetPrompt.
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

// TestCavemanSetStyleValid covers the branch where SetStyle accepts a valid style.
func TestCavemanSetStyleValid(t *testing.T) {
	ci := NewCavemanInjector(true, "concise")
	ci.SetStyle("terse")
	if ci.Style != CavemanStyleTerse {
		t.Fatalf("style = %s, want %s", ci.Style, CavemanStyleTerse)
	}
}

// TestFormatCavemanStatus covers the disabled, truncation, and invalid-style fallback branches of status formatting.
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

// TestFilterDedupLogEmptyLines covers the branch that keeps empty lines in deduplicated logs.
func TestFilterDedupLogEmptyLines(t *testing.T) {
	got := FilterDedupLog("\nA\nA\nA", 8000)
	want := "\nA\n... (2 repeated lines) ..."
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestFilterPathEdgeCases covers the single-line, empty-line-skipped, and no-common-prefix branches.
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

// TestFindCommonPrefixEmpty covers the empty input branch.
func TestFindCommonPrefixEmpty(t *testing.T) {
	if got := findCommonPrefix(nil); got != "" {
		t.Errorf("empty input prefix = %q, want empty", got)
	}
}

// TestApplyPipelineToMessagesTypedBlocks covers content blocks of type []map[string]any plus non-text blocks and Gemini non-object responses.
func TestApplyPipelineToMessagesTypedBlocks(t *testing.T) {
	p := NewPipeline(true, 1000)
	original := bigToolOutput()

	// The message content is of type []map[string]any.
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

	// Inside tool_result is []map[string]any containing a non-text block (should remain unchanged).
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

	// The Gemini functionResponse response should be kept as-is when it is not an object.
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
