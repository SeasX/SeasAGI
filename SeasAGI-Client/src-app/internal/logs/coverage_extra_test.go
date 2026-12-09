package logs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestNewServiceLoadsFromHomeDir verifies that NewService locates the log file under $HOME and can read already-persisted records.
func TestNewServiceLoadsFromHomeDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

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

// TestLoadFromDiskBackfillsUnsignedAppendLog verifies that loading an append log without hashes backfills the hash chain.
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

// TestPersistToDiskMkdirFailure covers the branch where directory creation fails (the parent path is a regular file).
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

// TestPersistToDiskWriteFailure covers the branch where writing the temp file fails (the temp file path is occupied by a directory).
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

// TestPersistToDiskRenameFailure covers the branch where rename fails (the target path is occupied by a directory).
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

// TestAppendLogToDiskMkdirFailure covers the branch where directory creation fails during append writing.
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

// TestAppendLogToDiskOpenFailure covers the branch where opening the file fails during append writing (the path is a directory).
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

// TestListLogsFilteredNegativeOffset verifies that a negative offset is clamped to zero.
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

// TestFilterByTimeRangeInvalidAndUpperBound covers the invalid-timestamp and upper-bound branches in time filtering.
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

// TestVerifyIntegrityDetectsBrokenLink covers the adjacent-link validation branch where PrevHash does not match the previous record's hash.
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
