package logs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestNewServiceLoadsFromHomeDir 验证 NewService 会按 $HOME 定位日志文件，并能读取已持久化的记录。
func TestNewServiceLoadsFromHomeDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	s := NewService()
	wantPath := filepath.Join(home, ".seasagi", "logs.json")
	if s.filePath != wantPath {
		t.Fatalf("filePath = %q, want %q", s.filePath, wantPath)
	}
	if len(s.logs) != 0 {
		t.Fatalf("new service should start empty, got %d logs", len(s.logs))
	}

	if err := s.RecordLog(RequestLog{RequestID: "r1"}); err != nil {
		t.Fatalf("RecordLog: %v", err)
	}

	reloaded := NewService()
	if len(reloaded.logs) != 1 || reloaded.logs[0].RequestID != "r1" {
		t.Fatalf("reloaded service should hold r1, got %+v", reloaded.logs)
	}
}

// TestLoadFromDiskBackfillsUnsignedAppendLog 验证加载无哈希的追加日志时会回填哈希链。
func TestLoadFromDiskBackfillsUnsignedAppendLog(t *testing.T) {
	older, _ := json.Marshal(RequestLog{RequestID: "older"})
	newer, _ := json.Marshal(RequestLog{RequestID: "newer"})
	path := filepath.Join(t.TempDir(), "logs.json")
	data := append(append(older, '\n'), newer...)
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	s := &Service{filePath: path}
	s.loadFromDisk()
	if len(s.logs) != 2 {
		t.Fatalf("expected 2 logs, got %d", len(s.logs))
	}
	if !logsHaveIntegrity(s.logs) {
		t.Fatal("unsigned append log should be backfilled with hashes")
	}
	if idx := s.VerifyIntegrity(); idx != -1 {
		t.Fatalf("backfilled chain should verify, broken at %d", idx)
	}
}

// TestPersistToDiskMkdirFailure 覆盖创建目录失败的分支（父路径是一个普通文件）。
func TestPersistToDiskMkdirFailure(t *testing.T) {
	base := t.TempDir()
	blocker := filepath.Join(base, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Service{filePath: filepath.Join(blocker, "logs.json")}
	s.persistToDisk()
	if _, err := os.Stat(filepath.Join(blocker, "logs.json")); err == nil {
		t.Fatal("persist should not create a file when its parent is a regular file")
	}
}

// TestPersistToDiskWriteFailure 覆盖写临时文件失败的分支（临时文件路径被目录占用）。
func TestPersistToDiskWriteFailure(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "logs.json")
	if err := os.Mkdir(filepath.Join(dir, "logs.json.tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	s := &Service{filePath: fp}
	s.persistToDisk()
	if _, err := os.Stat(fp); err == nil {
		t.Fatal("persist should not succeed when the temp path is a directory")
	}
}

// TestPersistToDiskRenameFailure 覆盖重命名失败的分支（目标路径被目录占用）。
func TestPersistToDiskRenameFailure(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "logs.json")
	if err := os.Mkdir(fp, 0o700); err != nil {
		t.Fatal(err)
	}
	s := &Service{filePath: fp}
	s.persistToDisk()
	info, err := os.Stat(fp)
	if err != nil || !info.IsDir() {
		t.Fatal("the directory occupying the target path should be left unchanged")
	}
}

// TestAppendLogToDiskMkdirFailure 覆盖追加写时创建目录失败的分支。
func TestAppendLogToDiskMkdirFailure(t *testing.T) {
	base := t.TempDir()
	blocker := filepath.Join(base, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Service{filePath: filepath.Join(blocker, "logs.json")}
	if s.appendLogToDisk(RequestLog{RequestID: "r"}) {
		t.Fatal("append should fail when the parent path is a regular file")
	}
}

// TestAppendLogToDiskOpenFailure 覆盖追加写时打开文件失败的分支（路径是一个目录）。
func TestAppendLogToDiskOpenFailure(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "logs.json")
	if err := os.Mkdir(fp, 0o700); err != nil {
		t.Fatal(err)
	}
	s := &Service{filePath: fp}
	if s.appendLogToDisk(RequestLog{RequestID: "r"}) {
		t.Fatal("append should fail when the log path is a directory")
	}
}

// TestListLogsFilteredNegativeOffset 验证负 offset 会被归零。
func TestListLogsFilteredNegativeOffset(t *testing.T) {
	s := newTestService(t)
	_ = s.RecordLog(RequestLog{RequestID: "r1"})

	got, err := s.ListLogsFiltered(0, -3, "", "", "", "", "")
	if err != nil {
		t.Fatalf("ListLogsFiltered: %v", err)
	}
	if len(got) != 1 || got[0].RequestID != "r1" {
		t.Fatalf("negative offset should be treated as 0, got %+v", got)
	}
}

// TestFilterByTimeRangeInvalidAndUpperBound 覆盖时间过滤中的非法时间戳与上界分支。
func TestFilterByTimeRangeInvalidAndUpperBound(t *testing.T) {
	s := newTestService(t)
	_ = s.RecordLog(RequestLog{RequestID: "bad", CreatedAt: "not-a-time"})
	_ = s.RecordLog(RequestLog{RequestID: "early", CreatedAt: "2024-01-01T00:00:00Z"})

	from, _ := s.ListLogsFiltered(0, 0, "", "", "2023-01-01T00:00:00Z", "", "")
	if len(from) != 1 || from[0].RequestID != "early" {
		t.Fatalf("invalid timestamp should be skipped, got %+v", from)
	}

	upper, _ := s.ListLogsFiltered(0, 0, "", "", "", "2023-06-01T00:00:00Z", "")
	if len(upper) != 0 {
		t.Fatalf("records after the upper bound should be excluded, got %+v", upper)
	}
}

// TestVerifyIntegrityDetectsBrokenLink 覆盖 PrevHash 与上一条记录哈希不匹配的相邻链接校验分支。
func TestVerifyIntegrityDetectsBrokenLink(t *testing.T) {
	older := RequestLog{RequestID: "older", Status: "ok"}
	older.PrevHash = genesisHash
	older.Hash = computeLogHash(genesisHash, older)

	newer := RequestLog{RequestID: "newer", Status: "ok"}
	newer.PrevHash = "deadbeef"
	newer.Hash = computeLogHash(newer.PrevHash, newer)

	s := &Service{logs: []RequestLog{newer, older}}
	if idx := s.VerifyIntegrity(); idx != 0 {
		t.Fatalf("broken link should be detected at index 0, got %d", idx)
	}
}
