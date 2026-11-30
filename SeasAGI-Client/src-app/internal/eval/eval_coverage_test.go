package eval

import (
	"os"
	"path/filepath"
	"testing"
)

// TestEvalRunSuiteValidation 覆盖 nil suite 与空用例两种非法输入。
func TestEvalRunSuiteValidation(t *testing.T) {
	runner := NewRunner(mockExecutor("ok"))

	if _, err := runner.RunSuite(nil); err == nil {
		t.Fatal("nil suite 应返回错误")
	}
	if _, err := runner.RunSuite(&EvalSuite{ID: "empty"}); err == nil {
		t.Fatal("空用例 suite 应返回错误")
	}
}

// TestEvalRunCaseNilExecutor 覆盖未设置 executor 时按 error 计数的分支。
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

// TestEvalMatchUnknownStrategy 覆盖未知匹配策略走 default 分支。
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

// TestEvalMatchHelpers 覆盖三个导出的匹配辅助函数。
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

// TestEvalGenerateSummaryEmpty 覆盖空运行列表与总用例数为 0 的汇总分支。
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

// TestEvalStoreRejectsInvalidIDs 覆盖 ID 校验失败的各入口。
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

// TestEvalStoreDirErrors 覆盖数据目录本身是文件时的建目录/列举错误。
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

// TestEvalSaveSuiteMarshalError 覆盖用例 Metadata 含不可序列化值时的序列化错误。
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

// TestEvalListSuites 覆盖文件过滤、坏文件跳过与按创建时间倒序。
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

	// 子目录应被跳过
	if err := os.MkdirAll(filepath.Join(tmpDir, "subdir"), 0755); err != nil {
		t.Fatalf("创建子目录失败: %v", err)
	}
	// 非 suite 文件名应被跳过
	if err := os.WriteFile(filepath.Join(tmpDir, "notes.json"), []byte("{}"), 0644); err != nil {
		t.Fatalf("写入 notes 失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "suite-x.ini"), []byte("{}"), 0644); err != nil {
		t.Fatalf("写入 ini 失败: %v", err)
	}
	// 坏 JSON 应被跳过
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

// TestEvalLoadErrors 覆盖文件不存在与坏 JSON 的加载错误。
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

// TestEvalListRunsSkipsInvalid 覆盖运行记录的过滤、跳过与排序。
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

	// 目标不在列表中时应返回 nil
	latest, err := store.GetLatestRunForTarget(TargetModel, "missing-model")
	if err != nil {
		t.Fatalf("GetLatestRunForTarget 失败: %v", err)
	}
	if latest != nil {
		t.Fatalf("不存在目标时应返回 nil，实际 %+v", latest)
	}
}

// TestEvalDeleteSuiteAndRun 覆盖删除成功路径。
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
