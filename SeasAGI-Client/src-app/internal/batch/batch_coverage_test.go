package batch

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// makeCheckpointItems 构造 EnsureCheckpoints 需要的匿名结构切片。
func makeCheckpointItems(lineNumbers ...int) []struct {
	LineNumber int
	CustomID   string
} {
	items := make([]struct {
		LineNumber int
		CustomID   string
	}, 0, len(lineNumbers))
	for _, n := range lineNumbers {
		items = append(items, struct {
			LineNumber int
			CustomID   string
		}{LineNumber: n, CustomID: fmt.Sprintf("req-%d", n)})
	}
	return items
}

// TestBatchCreateMkdirError 覆盖数据目录本身是文件时的建目录错误。
func TestBatchCreateMkdirError(t *testing.T) {
	tmpDir := t.TempDir()
	dataFile := filepath.Join(tmpDir, "data-as-file")
	if err := os.WriteFile(dataFile, []byte("x"), 0o600); err != nil {
		t.Fatalf("准备文件失败: %v", err)
	}
	store := NewStore(dataFile)

	if _, err := store.CreateBatch("/v1/chat", "24h", "f1", "k1", "gpt-4", nil); err == nil {
		t.Fatal("数据目录不可用时 CreateBatch 应返回错误")
	}
}

// TestBatchCreateMarshalError 覆盖 metadata 含不可序列化值时的保存错误。
func TestBatchCreateMarshalError(t *testing.T) {
	store := NewStore(t.TempDir())
	_, err := store.CreateBatch("/v1/chat", "24h", "f1", "k1", "gpt-4",
		map[string]interface{}{"fn": func() {}})
	if err == nil {
		t.Fatal("不可序列化的 metadata 应返回错误")
	}
}

// TestBatchGetBatchCorrupt 覆盖读取坏 JSON 与不存在记录的路径。
func TestBatchGetBatchCorrupt(t *testing.T) {
	tmpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpDir, "batch-bad.json"), []byte("{"), 0o600); err != nil {
		t.Fatalf("准备坏 batch 文件失败: %v", err)
	}
	store := NewStore(tmpDir)

	if _, err := store.GetBatch("bad"); err == nil {
		t.Fatal("坏 JSON 应返回错误")
	}
	if _, err := store.UpdateBatchStatus("bad", StatusInProgress); err == nil {
		t.Fatal("坏 JSON 更新状态应返回错误")
	}
	if _, err := store.GetBatch("missing"); err == nil {
		t.Fatal("不存在的 batch 应返回错误")
	}
	if err := store.UpdateRequestCounts("missing", 1, 1, 0); err == nil {
		t.Fatal("更新不存在记录的计数应返回错误")
	}
}

// TestBatchUpdateRequestCounts 覆盖更新请求计数的成功路径。
func TestBatchUpdateRequestCounts(t *testing.T) {
	store := NewStore(t.TempDir())
	record, err := store.CreateBatch("/v1/chat", "24h", "f1", "k1", "gpt-4", nil)
	if err != nil {
		t.Fatalf("创建 batch 失败: %v", err)
	}

	if err := store.UpdateRequestCounts(record.ID, 10, 7, 3); err != nil {
		t.Fatalf("更新计数失败: %v", err)
	}
	got, err := store.GetBatch(record.ID)
	if err != nil {
		t.Fatalf("读取 batch 失败: %v", err)
	}
	if got.RequestCountsTotal != 10 || got.RequestCountsCompleted != 7 || got.RequestCountsFailed != 3 {
		t.Fatalf("计数不匹配: %+v", got)
	}
}

// TestBatchStatusTimestampFields 覆盖 failed / cancelling / cancelled 的时间戳分支。
func TestBatchStatusTimestampFields(t *testing.T) {
	store := NewStore(t.TempDir())

	// validating → failed
	r1, _ := store.CreateBatch("/v1/chat", "24h", "f1", "k1", "gpt-4", nil)
	failed, err := store.UpdateBatchStatus(r1.ID, StatusFailed)
	if err != nil {
		t.Fatalf("validating → failed 应成功: %v", err)
	}
	if failed.FailedAt == 0 {
		t.Fatal("FailedAt 应被设置")
	}

	// validating → in_progress → cancelling → cancelled
	r2, _ := store.CreateBatch("/v1/chat", "24h", "f2", "k1", "gpt-4", nil)
	if _, err := store.UpdateBatchStatus(r2.ID, StatusInProgress); err != nil {
		t.Fatalf("→ in_progress 失败: %v", err)
	}
	cancelling, err := store.UpdateBatchStatus(r2.ID, StatusCancelling)
	if err != nil {
		t.Fatalf("→ cancelling 失败: %v", err)
	}
	if cancelling.CancellingAt == 0 {
		t.Fatal("CancellingAt 应被设置")
	}
	cancelled, err := store.UpdateBatchStatus(r2.ID, StatusCancelled)
	if err != nil {
		t.Fatalf("→ cancelled 失败: %v", err)
	}
	if cancelled.CancelledAt == 0 {
		t.Fatal("CancelledAt 应被设置")
	}

	// in_progress → failed
	r3, _ := store.CreateBatch("/v1/chat", "24h", "f3", "k1", "gpt-4", nil)
	if _, err := store.UpdateBatchStatus(r3.ID, StatusInProgress); err != nil {
		t.Fatalf("→ in_progress 失败: %v", err)
	}
	if _, err := store.UpdateBatchStatus(r3.ID, StatusFailed); err != nil {
		t.Fatalf("in_progress → failed 应成功: %v", err)
	}
}

// TestBatchDeleteBatch 覆盖删除 batch 及其检查点，以及重复删除报错。
func TestBatchDeleteBatch(t *testing.T) {
	store := NewStore(t.TempDir())
	record, err := store.CreateBatch("/v1/chat", "24h", "f1", "k1", "gpt-4", nil)
	if err != nil {
		t.Fatalf("创建 batch 失败: %v", err)
	}
	if err := store.EnsureCheckpoints(record.ID, makeCheckpointItems(1, 2)); err != nil {
		t.Fatalf("创建检查点失败: %v", err)
	}

	if err := store.DeleteBatch(record.ID); err != nil {
		t.Fatalf("删除 batch 失败: %v", err)
	}
	if _, err := store.GetBatch(record.ID); err == nil {
		t.Fatal("已删除的 batch 不应可读取")
	}
	if _, err := store.ListCheckpoints(record.ID); err == nil {
		t.Fatal("已删除的检查点不应可读取")
	}

	if err := store.DeleteBatch(record.ID); err == nil {
		t.Fatal("重复删除应返回错误")
	}
}

// TestBatchListBatchesEdgeCases 覆盖目录不可用、坏文件、默认 limit 与游标未命中。
func TestBatchListBatchesEdgeCases(t *testing.T) {
	tmpDir := t.TempDir()
	dataFile := filepath.Join(tmpDir, "data-as-file")
	if err := os.WriteFile(dataFile, []byte("x"), 0o600); err != nil {
		t.Fatalf("准备文件失败: %v", err)
	}
	if _, err := NewStore(dataFile).ListBatches("", 10, ""); err == nil {
		t.Fatal("数据目录不可用时应返回错误")
	}

	dir := t.TempDir()
	store := NewStore(dir)
	valid, err := store.CreateBatch("/v1/chat", "24h", "f1", "k1", "gpt-4", nil)
	if err != nil {
		t.Fatalf("创建 batch 失败: %v", err)
	}

	// 坏 JSON、非 batch 文件、batch 前缀的目录都应被跳过
	if err := os.WriteFile(filepath.Join(dir, "batch-corrupt.json"), []byte("{"), 0o600); err != nil {
		t.Fatalf("准备坏文件失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.json"), []byte("{}"), 0o600); err != nil {
		t.Fatalf("准备非 batch 文件失败: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "batch-dir.json"), 0o700); err != nil {
		t.Fatalf("准备 batch 目录失败: %v", err)
	}

	// limit <= 0 时使用默认值
	page, err := store.ListBatches("", 0, "")
	if err != nil {
		t.Fatalf("ListBatches 失败: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != valid.ID {
		t.Fatalf("应只返回 1 条有效记录，实际 %+v", page.Items)
	}

	// 游标未命中时从头开始
	pageUnknown, err := store.ListBatches("", 10, "not-exist")
	if err != nil {
		t.Fatalf("ListBatches 失败: %v", err)
	}
	if len(pageUnknown.Items) != 1 {
		t.Fatalf("游标未命中应从 0 开始，实际 %d", len(pageUnknown.Items))
	}

	// 游标命中最后一条后无更多数据
	pageAfter, err := store.ListBatches("", 10, valid.ID)
	if err != nil {
		t.Fatalf("ListBatches 失败: %v", err)
	}
	if len(pageAfter.Items) != 0 || pageAfter.HasMore {
		t.Fatalf("游标命中最后一条后应为空，实际 %+v", pageAfter)
	}
}

// TestBatchDeleteCompletedBatchesEdgeCases 覆盖目录不可用、坏文件跳过与检查点清理。
func TestBatchDeleteCompletedBatchesEdgeCases(t *testing.T) {
	tmpDir := t.TempDir()
	dataFile := filepath.Join(tmpDir, "data-as-file")
	if err := os.WriteFile(dataFile, []byte("x"), 0o600); err != nil {
		t.Fatalf("准备文件失败: %v", err)
	}
	if _, err := NewStore(dataFile).DeleteCompletedBatches(); err == nil {
		t.Fatal("数据目录不可用时应返回错误")
	}

	dir := t.TempDir()
	store := NewStore(dir)
	record, err := store.CreateBatch("/v1/chat", "24h", "f1", "k1", "gpt-4", nil)
	if err != nil {
		t.Fatalf("创建 batch 失败: %v", err)
	}
	if err := store.EnsureCheckpoints(record.ID, makeCheckpointItems(1)); err != nil {
		t.Fatalf("创建检查点失败: %v", err)
	}
	for _, st := range []BatchStatus{StatusInProgress, StatusFinalizing, StatusCompleted} {
		if _, err := store.UpdateBatchStatus(record.ID, st); err != nil {
			t.Fatalf("状态转换失败: %v", err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "batch-corrupt.json"), []byte("{"), 0o600); err != nil {
		t.Fatalf("准备坏文件失败: %v", err)
	}

	deleted, err := store.DeleteCompletedBatches()
	if err != nil {
		t.Fatalf("批量清理失败: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("应删除 1 个，实际 %d", deleted)
	}
	if _, err := os.Stat(filepath.Join(dir, "checkpoints-"+record.ID+".json")); !os.IsNotExist(err) {
		t.Fatal("检查点文件应被删除")
	}
}

// TestBatchEnsureCheckpointsLoadError 覆盖检查点文件损坏时的加载错误。
func TestBatchEnsureCheckpointsLoadError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "checkpoints-b1.json"), []byte("{"), 0o600); err != nil {
		t.Fatalf("准备坏检查点文件失败: %v", err)
	}
	store := NewStore(dir)
	if err := store.EnsureCheckpoints("b1", makeCheckpointItems(1)); err == nil {
		t.Fatal("坏检查点文件应返回错误")
	}
}

// TestBatchCheckpointLoadErrors 覆盖损坏与缺失的检查点文件。
func TestBatchCheckpointLoadErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "checkpoints-bad.json"), []byte("{"), 0o600); err != nil {
		t.Fatalf("准备坏检查点文件失败: %v", err)
	}
	store := NewStore(dir)

	if _, err := store.ListCheckpoints("bad"); err == nil {
		t.Fatal("坏 JSON 应返回错误")
	}
	if _, err := store.GetPendingCheckpoints("bad"); err == nil {
		t.Fatal("坏 JSON 应返回错误")
	}
	if _, err := store.ListCheckpoints("missing"); err == nil {
		t.Fatal("缺失文件应返回错误")
	}
}

// TestBatchApplyCheckpointUpdatesProcessingUpsert 覆盖 processing 允许 upsert、customID 覆盖及结果/错误清理。
func TestBatchApplyCheckpointUpdatesProcessingUpsert(t *testing.T) {
	store := NewStore(t.TempDir())

	// processing 允许为不存在的行号创建检查点
	if err := store.ApplyCheckpointUpdates("b1", []CheckpointUpdate{
		{LineNumber: 5, CustomID: "c5", Status: CheckpointProcessing},
	}); err != nil {
		t.Fatalf("processing upsert 失败: %v", err)
	}
	all, err := store.ListCheckpoints("b1")
	if err != nil {
		t.Fatalf("读取检查点失败: %v", err)
	}
	if len(all) != 1 || all[0].Status != CheckpointProcessing || all[0].CustomID != "c5" {
		t.Fatalf("upsert 结果不匹配: %+v", all)
	}

	// completed：写入结果、覆盖 customID
	if err := store.ApplyCheckpointUpdates("b1", []CheckpointUpdate{
		{LineNumber: 5, CustomID: "c5b", Status: CheckpointCompleted, Result: "ok"},
	}); err != nil {
		t.Fatalf("completed 更新失败: %v", err)
	}
	all, _ = store.ListCheckpoints("b1")
	if all[0].Status != CheckpointCompleted || all[0].CustomID != "c5b" || all[0].Result != "ok" {
		t.Fatalf("completed 结果不匹配: %+v", all[0])
	}

	// errored：写入错误并清空结果
	if err := store.ApplyCheckpointUpdates("b1", []CheckpointUpdate{
		{LineNumber: 5, Status: CheckpointErrored, Error: "boom"},
	}); err != nil {
		t.Fatalf("errored 更新失败: %v", err)
	}
	all, _ = store.ListCheckpoints("b1")
	if all[0].Status != CheckpointErrored || all[0].Error != "boom" || all[0].Result != nil {
		t.Fatalf("errored 结果不匹配: %+v", all[0])
	}

	// 空更新直接返回
	if err := store.ApplyCheckpointUpdates("b1", nil); err != nil {
		t.Fatalf("空更新不应返回错误: %v", err)
	}
}

// TestBatchApplyCheckpointUpdatesMarshalError 覆盖结果含不可序列化值时保存失败。
func TestBatchApplyCheckpointUpdatesMarshalError(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.EnsureCheckpoints("b1", makeCheckpointItems(1)); err != nil {
		t.Fatalf("创建检查点失败: %v", err)
	}
	err := store.ApplyCheckpointUpdates("b1", []CheckpointUpdate{
		{LineNumber: 1, Status: CheckpointCompleted, Result: func() {}},
	})
	if err == nil {
		t.Fatal("不可序列化的结果应返回错误")
	}
}

// TestBatchIsValidTransition 覆盖合法、终态与未知来源状态。
func TestBatchIsValidTransition(t *testing.T) {
	if !IsValidTransition(StatusValidating, StatusValidating) {
		t.Fatal("相同状态应合法")
	}
	if !IsValidTransition(StatusValidating, StatusInProgress) {
		t.Fatal("validating → in_progress 应合法")
	}
	if IsValidTransition(StatusCompleted, StatusInProgress) {
		t.Fatal("终态到非终态应非法")
	}
	if IsValidTransition(BatchStatus("bogus"), StatusCompleted) {
		t.Fatal("未知来源状态应非法")
	}
}
