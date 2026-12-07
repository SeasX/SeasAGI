package eval

import (
	"os"
	"path/filepath"
	"testing"
)

// TestEvalRunSuiteValidation covers the two invalid inputs: nil suite and empty cases.
func TestEvalRunSuiteValidation(t *testing.T) {
	runner := NewRunner(mockExecutor("ok"))

	if _, err := runner.RunSuite(nil); err == nil {
		t.Fatal("nil suite 应返回错误")
	}
	if _, err := runner.RunSuite(&EvalSuite{ID: "empty"}); err == nil {
		t.Fatal("空用例 suite 应返回错误")
	}
}

// TestEvalRunCaseNilExecutor covers the branch that counts as errors when executor is not set.
func TestEvalRunCaseNilExecutor(t *testing.T) {
	runner := NewRunner(nil)
	run, err := runner.RunSuite(&EvalSuite{
		ID:    "suite-nil-exec",
		Cases: []EvalCase{{ID: "c1", Name: "无 executor", Prompt: "p"}},
	})
	if err != nil {
		t.Fatalf("运行不应返回错误: %v", err)
	}
	if run.Errors != 1 {
		t.Fatalf("应有 1 个 error，实际 %d", run.Errors)
	}
	if run.Results[0].Error != "executor 未设置" {
		t.Fatalf("错误信息不匹配: %q", run.Results[0].Error)
	}
}

// TestEvalMatchUnknownStrategy covers the default branch for an unknown match strategy.
func TestEvalMatchUnknownStrategy(t *testing.T) {
	runner := NewRunner(mockExecutor("anything"))
	run, err := runner.RunSuite(&EvalSuite{
		ID:    "suite-unknown-match",
		Cases: []EvalCase{{ID: "c1", Name: "未知策略", Prompt: "p", Expected: "x", Match: MatchStrategy("bogus")}},
	})
	if err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	if run.Failed != 1 {
		t.Fatalf("未知策略应失败，实际 failed=%d", run.Failed)
	}
}

// TestEvalMatchHelpers covers the three exported match helper functions.
func TestEvalMatchHelpers(t *testing.T) {
	if !MatchContainsOutput("hello world", "world") {
		t.Fatal("Contains 应命中")
	}
	if MatchContainsOutput("hello", "world") {
		t.Fatal("Contains 不应命中")
	}
	if !MatchExactOutput("  yes  ", "yes") {
		t.Fatal("Exact 应忽略首尾空白")
	}
	if MatchExactOutput("yes no", "yes") {
		t.Fatal("Exact 不应命中")
	}
	if !MatchRegexOutput("abc123", `[a-z]+\d+`) {
		t.Fatal("Regex 应命中")
	}
	if MatchRegexOutput("abc", `[`) {
		t.Fatal("非法正则应返回 false")
	}
}

// TestEvalGenerateSummaryEmpty covers the summary branches for an empty run list and a total case count of 0.
func TestEvalGenerateSummaryEmpty(t *testing.T) {
	empty := GenerateSummary(nil)
	if empty.TotalRuns != 0 {
		t.Fatalf("总运行数应为 0，实际 %d", empty.TotalRuns)
	}
	if empty.GeneratedAt == "" {
		t.Fatal("GeneratedAt 不应为空")
	}
	if empty.PerSuite != nil {
		t.Fatalf("空输入不应产生 per suite，实际 %v", empty.PerSuite)
	}

	zero := GenerateSummary([]*PersistedEvalRun{{Total: 0, Passed: 0}})
	if zero.OverallPassRate != 0 {
		t.Fatalf("总用例数为 0 时通过率应为 0，实际 %f", zero.OverallPassRate)
	}
	if zero.TotalRuns != 1 {
		t.Fatalf("总运行数应为 1，实际 %d", zero.TotalRuns)
	}
}

// TestEvalStoreRejectsInvalidIDs covers the various entry points where ID validation fails.
func TestEvalStoreRejectsInvalidIDs(t *testing.T) {
	store := NewStore(t.TempDir())

	if err := store.SaveSuite(nil); err == nil {
		t.Fatal("nil suite 应返回错误")
	}
	if err := store.SaveSuite(&EvalSuite{ID: "a/b"}); err == nil {
		t.Fatal("含路径分隔符的 suite ID 应返回错误")
	}
	if _, err := store.LoadSuite(""); err == nil {
		t.Fatal("空 suite ID 应返回错误")
	}
	if err := store.SaveRun(nil); err == nil {
		t.Fatal("nil run 应返回错误")
	}
	if err := store.SaveRun(&PersistedEvalRun{ID: "."}); err == nil {
		t.Fatal("非法 run ID 应返回错误")
	}
	if _, err := store.LoadRun("../escape"); err == nil {
		t.Fatal("非法 run ID 应返回错误")
	}
	if err := store.DeleteSuite("a/b"); err == nil {
		t.Fatal("非法 suite ID 删除应返回错误")
	}
	if err := store.DeleteRun(""); err == nil {
		t.Fatal("非法 run ID 删除应返回错误")
	}
}

// TestEvalStoreDirErrors covers the directory-creation/listing errors when the data directory itself is a file.
func TestEvalStoreDirErrors(t *testing.T) {
	tmpDir := t.TempDir()
	dataFile := filepath.Join(tmpDir, "data-as-file")
	if err := os.WriteFile(dataFile, []byte("x"), 0644); err != nil {
		t.Fatalf("准备文件失败: %v", err)
	}
	store := NewStore(dataFile)

	if err := store.SaveSuite(&EvalSuite{ID: "s1"}); err == nil {
		t.Fatal("SaveSuite 应返回创建目录错误")
	}
	if err := store.SaveRun(&PersistedEvalRun{ID: "r1"}); err == nil {
		t.Fatal("SaveRun 应返回创建目录错误")
	}
	if _, err := store.ListSuites(); err == nil {
		t.Fatal("ListSuites 应返回读取目录错误")
	}
	if _, err := store.ListRuns(); err == nil {
		t.Fatal("ListRuns 应返回读取目录错误")
	}
	if _, err := store.ListRunsByTarget(TargetModel, "m"); err == nil {
		t.Fatal("ListRunsByTarget 应返回错误")
	}
	if _, err := store.ListRunsBySuite("s1"); err == nil {
		t.Fatal("ListRunsBySuite 应返回错误")
	}
	if _, err := store.GetLatestRunForTarget(TargetModel, "m"); err == nil {
		t.Fatal("GetLatestRunForTarget 应返回错误")
	}
}

// TestEvalSaveSuiteMarshalError covers the serialization error when the case Metadata contains a non-serializable value.
func TestEvalSaveSuiteMarshalError(t *testing.T) {
	store := NewStore(t.TempDir())
	suite := &EvalSuite{
		ID: "suite-bad-meta",
		Cases: []EvalCase{{
			ID:       "c1",
			Metadata: map[string]interface{}{"fn": func() {}},
		}},
	}
	if err := store.SaveSuite(suite); err == nil {
		t.Fatal("不可序列化的 metadata 应返回错误")
	}
}

// TestEvalListSuites covers file filtering, skipping corrupt files, and reverse ordering by creation time.
func TestEvalListSuites(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewStore(tmpDir)

	older := &EvalSuite{ID: "s-older", CreatedAt: "2024-01-01T00:00:00Z"}
	newer := &EvalSuite{ID: "s-newer", CreatedAt: "2024-02-01T00:00:00Z"}
	for _, s := range []*EvalSuite{older, newer} {
		if err := store.SaveSuite(s); err != nil {
			t.Fatalf("保存 suite 失败: %v", err)
		}
	}

	// Subdirectories should be skipped
	if err := os.MkdirAll(filepath.Join(tmpDir, "subdir"), 0755); err != nil {
		t.Fatalf("创建子目录失败: %v", err)
	}
	// Non-suite file names should be skipped
	if err := os.WriteFile(filepath.Join(tmpDir, "notes.json"), []byte("{}"), 0644); err != nil {
		t.Fatalf("写入 notes 失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "suite-x.ini"), []byte("{}"), 0644); err != nil {
		t.Fatalf("写入 ini 失败: %v", err)
	}
	// Corrupt JSON should be skipped
	if err := os.WriteFile(filepath.Join(tmpDir, "suite-bad.json"), []byte("{"), 0644); err != nil {
		t.Fatalf("写入坏文件失败: %v", err)
	}

	suites, err := store.ListSuites()
	if err != nil {
		t.Fatalf("ListSuites 失败: %v", err)
	}
	if len(suites) != 2 {
		t.Fatalf("应有 2 个 suite，实际 %d", len(suites))
	}
	if suites[0].ID != "s-newer" {
		t.Fatalf("应按 CreatedAt 倒序，首条应为 s-newer，实际 %s", suites[0].ID)
	}
}

// TestEvalLoadErrors covers the load errors for a missing file and corrupt JSON.
func TestEvalLoadErrors(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewStore(tmpDir)

	if _, err := store.LoadSuite("nope"); err == nil {
		t.Fatal("不存在的 suite 应返回错误")
	}
	if _, err := store.LoadRun("nope"); err == nil {
		t.Fatal("不存在的 run 应返回错误")
	}

	if err := os.WriteFile(filepath.Join(tmpDir, "suite-corrupt.json"), []byte("{"), 0644); err != nil {
		t.Fatalf("写入坏 suite 失败: %v", err)
	}
	if _, err := store.LoadSuite("corrupt"); err == nil {
		t.Fatal("坏 JSON suite 应返回错误")
	}

	if err := os.WriteFile(filepath.Join(tmpDir, "run-corrupt.json"), []byte("{"), 0644); err != nil {
		t.Fatalf("写入坏 run 失败: %v", err)
	}
	if _, err := store.LoadRun("corrupt"); err == nil {
		t.Fatal("坏 JSON run 应返回错误")
	}
}

// TestEvalListRunsSkipsInvalid covers filtering, skipping, and sorting of run records.
func TestEvalListRunsSkipsInvalid(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewStore(tmpDir)

	runs := []*PersistedEvalRun{
		{ID: "r-older", SuiteID: "suite-a", TargetType: TargetModel, TargetRef: "m-a", CreatedAt: "2024-01-01T00:00:00Z"},
		{ID: "r-newer", SuiteID: "suite-b", TargetType: TargetModel, TargetRef: "m-b", CreatedAt: "2024-03-01T00:00:00Z"},
	}
	for _, r := range runs {
		if err := store.SaveRun(r); err != nil {
			t.Fatalf("保存 run 失败: %v", err)
		}
	}

	if err := os.MkdirAll(filepath.Join(tmpDir, "subdir"), 0755); err != nil {
		t.Fatalf("创建子目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "run-x.txt"), []byte("{}"), 0644); err != nil {
		t.Fatalf("写入非 run 文件失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "run-bad.json"), []byte("{"), 0644); err != nil {
		t.Fatalf("写入坏 run 文件失败: %v", err)
	}

	all, err := store.ListRuns()
	if err != nil {
		t.Fatalf("ListRuns 失败: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("应有 2 条 run，实际 %d", len(all))
	}
	if all[0].ID != "r-newer" {
		t.Fatalf("应按 CreatedAt 倒序，首条应为 r-newer，实际 %s", all[0].ID)
	}

	bySuite, err := store.ListRunsBySuite("suite-a")
	if err != nil {
		t.Fatalf("ListRunsBySuite 失败: %v", err)
	}
	if len(bySuite) != 1 || bySuite[0].ID != "r-older" {
		t.Fatalf("suite-a 过滤结果不匹配: %+v", bySuite)
	}

	// Should return nil when the target is not in the list
	latest, err := store.GetLatestRunForTarget(TargetModel, "missing-model")
	if err != nil {
		t.Fatalf("GetLatestRunForTarget 失败: %v", err)
	}
	if latest != nil {
		t.Fatalf("不存在目标时应返回 nil，实际 %+v", latest)
	}
}

// TestEvalDeleteSuiteAndRun covers the deletion success path.
func TestEvalDeleteSuiteAndRun(t *testing.T) {
	store := NewStore(t.TempDir())

	if err := store.SaveSuite(&EvalSuite{ID: "s-del"}); err != nil {
		t.Fatalf("保存 suite 失败: %v", err)
	}
	if err := store.DeleteSuite("s-del"); err != nil {
		t.Fatalf("删除 suite 失败: %v", err)
	}
	if _, err := store.LoadSuite("s-del"); err == nil {
		t.Fatal("已删除的 suite 不应可加载")
	}

	if err := store.SaveRun(&PersistedEvalRun{ID: "r-del"}); err != nil {
		t.Fatalf("保存 run 失败: %v", err)
	}
	if err := store.DeleteRun("r-del"); err != nil {
		t.Fatalf("删除 run 失败: %v", err)
	}
	if _, err := store.LoadRun("r-del"); err == nil {
		t.Fatal("已删除的 run 不应可加载")
	}
}
