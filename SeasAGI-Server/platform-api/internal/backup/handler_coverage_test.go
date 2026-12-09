package backup

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

func newBackupRouter() *gin.Engine {
	r := gin.New()
	r.POST("/backups", CreateBackup)
	r.GET("/backups", ListBackups)
	r.GET("/backups/:id", GetBackup)
	r.DELETE("/backups/:id", DeleteBackup)
	r.POST("/backups/:id/restore", RestoreBackup)
	r.POST("/backups/:id/verify", VerifyBackup)
	return r
}

func perform(r *gin.Engine, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	r.ServeHTTP(rec, req)
	return rec
}

func insertBackupRecord(t *testing.T, id, path, checksum string, size int64, expiresAt, restoredAt string) {
	t.Helper()
	var exp, res any
	if expiresAt != "" {
		exp = expiresAt
	}
	if restoredAt != "" {
		res = restoredAt
	}
	if _, err := database.DB.Exec(
		`INSERT INTO seasagi_backups (backup_id, filename, file_path, file_size, sha256_checksum, status, triggered_by, expires_at, restored_at)
		 VALUES (?, ?, ?, ?, ?, 'completed', 'test', ?, ?)`,
		id, filepath.Base(path), path, size, checksum, exp, res,
	); err != nil {
		t.Fatalf("insert backup record failed: %v", err)
	}
}

// CreateBackup creates a file and writes a record on the happy path; ListBackups can list that record.
func TestCreateBackupAndList(t *testing.T) {
	initTestDB(t)
	backupDir := t.TempDir()
	t.Setenv("BACKUP_DIR", backupDir)

	r := newBackupRouter()
	rec := perform(r, http.MethodPost, "/backups")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create response failed: %v", err)
	}
	backupID, _ := created["backup_id"].(string)
	filePath, _ := created["file_path"].(string)
	checksum, _ := created["sha256_checksum"].(string)
	if backupID == "" || filePath == "" || checksum == "" {
		t.Fatalf("unexpected create response: %v", created)
	}
	if _, err := os.Stat(filePath); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}
	if filepath.Dir(filePath) != backupDir {
		t.Fatalf("backup written to %q, want under %q", filePath, backupDir)
	}

	// Append a record carrying both expires_at and restored_at to cover the non-empty branch.
	insertBackupRecord(t, "with-times", filepath.Join(backupDir, "with-times.db"), "abc", 1,
		"2026-01-01 00:00:00", "2026-01-02 00:00:00")

	listRec := perform(r, http.MethodGet, "/backups")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", listRec.Code, listRec.Body.String())
	}
	var list struct {
		Data []BackupRecord `json:"data"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list response failed: %v", err)
	}
	if len(list.Data) != 2 {
		t.Fatalf("list size = %d, want 2", len(list.Data))
	}
	var found bool
	for _, b := range list.Data {
		if b.BackupID == "with-times" {
			found = true
			if b.ExpiresAt == "" || b.RestoredAt == "" {
				t.Fatalf("expected expires/restored populated: %+v", b)
			}
		}
	}
	if !found {
		t.Fatal("record with-times not found in list")
	}
}

// When backupDir is not configured explicitly it defaults to the backups subdirectory under the database directory.
func TestBackupDirDefault(t *testing.T) {
	dbPath := initTestDB(t)
	t.Setenv("BACKUP_DIR", "")

	dir := backupDir()
	want := filepath.Join(filepath.Dir(dbPath), "backups")
	if dir != want {
		t.Fatalf("backupDir() = %q, want %q", dir, want)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("expected backup dir to exist: %v", err)
	}
}

// When the backup directory is not writable (occupied by a file with the same name) VACUUM INTO fails and the endpoint returns 500.
func TestCreateBackupVacuumError(t *testing.T) {
	initTestDB(t)
	notDir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(notDir, []byte("x"), 0644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}
	t.Setenv("BACKUP_DIR", notDir)

	r := newBackupRouter()
	rec := perform(r, http.MethodPost, "/backups")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body.String())
	}
}

// When the backup record table is missing the write fails and the endpoint returns 500.
func TestCreateBackupInsertError(t *testing.T) {
	initTestDB(t)
	t.Setenv("BACKUP_DIR", t.TempDir())
	if _, err := database.DB.Exec(`DROP TABLE seasagi_backups`); err != nil {
		t.Fatalf("drop table failed: %v", err)
	}

	r := newBackupRouter()
	rec := perform(r, http.MethodPost, "/backups")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body.String())
	}
}

// ListBackups returns 500 when the record table is missing.
func TestListBackupsQueryError(t *testing.T) {
	initTestDB(t)
	if _, err := database.DB.Exec(`DROP TABLE seasagi_backups`); err != nil {
		t.Fatalf("drop table failed: %v", err)
	}

	r := newBackupRouter()
	rec := perform(r, http.MethodGet, "/backups")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body.String())
	}
}

// GetBackup: the happy path and the not-found path.
func TestGetBackup(t *testing.T) {
	initTestDB(t)
	insertBackupRecord(t, "get-1", filepath.Join(t.TempDir(), "g.db"), "sum", 5,
		"2026-01-01 00:00:00", "2026-01-02 00:00:00")

	r := newBackupRouter()
	rec := perform(r, http.MethodGet, "/backups/get-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got BackupRecord
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if got.BackupID != "get-1" || got.ExpiresAt == "" || got.RestoredAt == "" {
		t.Fatalf("unexpected record: %+v", got)
	}

	missing := perform(r, http.MethodGet, "/backups/nope")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404", missing.Code)
	}
}

// DeleteBackup removes the file and the record normally and returns 404 when absent.
func TestDeleteBackup(t *testing.T) {
	initTestDB(t)
	filePath := filepath.Join(t.TempDir(), "del.db")
	if err := os.WriteFile(filePath, []byte("data"), 0644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}
	insertBackupRecord(t, "del-1", filePath, "sum", 4, "", "")

	r := newBackupRouter()
	rec := perform(r, http.MethodDelete, "/backups/del-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Fatal("expected backup file to be removed")
	}

	missing := perform(r, http.MethodDelete, "/backups/nope")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404", missing.Code)
	}
}

// DeleteBackup returns 500 when deleting the record fails (DELETE blocked by a trigger).
func TestDeleteBackupDeleteError(t *testing.T) {
	initTestDB(t)
	filePath := filepath.Join(t.TempDir(), "blocked.db")
	if err := os.WriteFile(filePath, []byte("data"), 0644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}
	insertBackupRecord(t, "blocked-del", filePath, "sum", 4, "", "")
	if _, err := database.DB.Exec(`CREATE TRIGGER block_backup_delete BEFORE DELETE ON seasagi_backups BEGIN SELECT RAISE(ABORT, 'blocked'); END`); err != nil {
		t.Fatalf("create trigger failed: %v", err)
	}

	r := newBackupRouter()
	rec := perform(r, http.MethodDelete, "/backups/blocked-del")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body.String())
	}
}

// VerifyBackup: verification success, verification failure, inaccessible file, and missing record.
func TestVerifyBackup(t *testing.T) {
	initTestDB(t)
	dir := t.TempDir()

	validPath := filepath.Join(dir, "valid.db")
	if err := os.WriteFile(validPath, []byte("hello backup"), 0644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}
	sum, size, err := computeChecksum(validPath)
	if err != nil {
		t.Fatalf("checksum failed: %v", err)
	}
	insertBackupRecord(t, "verify-ok", validPath, sum, size, "", "")
	insertBackupRecord(t, "verify-missing-file", filepath.Join(dir, "absent.db"), "sum", 0, "", "")

	r := newBackupRouter()

	okRec := perform(r, http.MethodPost, "/backups/verify-ok/verify")
	if okRec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", okRec.Code, okRec.Body.String())
	}
	var okBody map[string]any
	_ = json.Unmarshal(okRec.Body.Bytes(), &okBody)
	if okBody["valid"] != true {
		t.Fatalf("expected valid=true: %v", okBody)
	}

	// Verification should fail after the file contents are tampered with.
	if err := os.WriteFile(validPath, []byte("tampered"), 0644); err != nil {
		t.Fatalf("rewrite file failed: %v", err)
	}
	badRec := perform(r, http.MethodPost, "/backups/verify-ok/verify")
	var badBody map[string]any
	_ = json.Unmarshal(badRec.Body.Bytes(), &badBody)
	if badBody["valid"] != false {
		t.Fatalf("expected valid=false after tampering: %v", badBody)
	}

	missFile := perform(r, http.MethodPost, "/backups/verify-missing-file/verify")
	var missBody map[string]any
	_ = json.Unmarshal(missFile.Body.Bytes(), &missBody)
	if missBody["valid"] != false || missBody["error"] == nil {
		t.Fatalf("expected file-not-accessible response: %v", missBody)
	}

	notFound := perform(r, http.MethodPost, "/backups/nope/verify")
	if notFound.Code != http.StatusNotFound {
		t.Fatalf("not found status = %d, want 404", notFound.Code)
	}
}

// RestoreBackup: two error paths, missing record and inaccessible backup file.
func TestRestoreBackupErrorPaths(t *testing.T) {
	initTestDB(t)
	dir := t.TempDir()
	insertBackupRecord(t, "restore-missing-file", filepath.Join(dir, "absent.db"), "sum", 0, "", "")

	r := newBackupRouter()

	notFound := perform(r, http.MethodPost, "/backups/nope/restore")
	if notFound.Code != http.StatusNotFound {
		t.Fatalf("not found status = %d, want 404", notFound.Code)
	}

	inaccessible := perform(r, http.MethodPost, "/backups/restore-missing-file/restore")
	if inaccessible.Code != http.StatusInternalServerError {
		t.Fatalf("inaccessible status = %d, want 500: %s", inaccessible.Code, inaccessible.Body.String())
	}
}

// RestoreBackup: when the backup cannot pass migrations restoreDatabase fails and rolls back, and the endpoint returns 500.
func TestRestoreBackupFailsWhenRestoreDatabaseErrors(t *testing.T) {
	dbPath := initTestDB(t)
	insertUser(t, "user-keep", "keep@example.com")

	// Build a backup database that lacks a migration record while the columns already exist, so re-initialization must fail.
	craftPath := filepath.Join(t.TempDir(), "craft.db")
	if err := database.Init(craftPath); err != nil {
		t.Fatalf("init craft db failed: %v", err)
	}
	if _, err := database.DB.Exec(`DELETE FROM schema_migrations WHERE version = ?`, "2026-11-15-030-usage-idempotency"); err != nil {
		t.Fatalf("delete migration record failed: %v", err)
	}
	if err := database.Checkpoint(); err != nil {
		t.Fatalf("checkpoint craft db failed: %v", err)
	}
	database.Close()

	backupPath := filepath.Join(t.TempDir(), "craft-backup.db")
	if err := copyFileSync(craftPath, backupPath); err != nil {
		t.Fatalf("copy craft db failed: %v", err)
	}
	sum, size, err := computeChecksum(backupPath)
	if err != nil {
		t.Fatalf("checksum failed: %v", err)
	}

	// Restore the main database context.
	if err := database.Init(dbPath); err != nil {
		t.Fatalf("reinit main db failed: %v", err)
	}
	t.Cleanup(database.Close)
	insertBackupRecord(t, "restore-bad", backupPath, sum, size, "", "")

	r := newBackupRouter()
	rec := perform(r, http.MethodPost, "/backups/restore-bad/restore")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body.String())
	}
	if !userExists(t, "user-keep") {
		t.Fatal("original database must remain intact after failed restore")
	}
}

// restoreDatabase: a failing WAL checkpoint only logs a warning and recovery still completes.
func TestRestoreDatabaseCheckpointError(t *testing.T) {
	dbPath := initTestDB(t)
	insertUser(t, "keep-me", "keep@example.com")

	backupPath := filepath.Join(t.TempDir(), "good.db")
	if _, err := database.DB.Exec(fmt.Sprintf(`VACUUM INTO '%s'`, backupPath)); err != nil {
		t.Fatalf("create backup failed: %v", err)
	}

	// Close the connection handle without clearing database.DB so Checkpoint reports an error.
	if err := database.DB.Close(); err != nil {
		t.Fatalf("close db failed: %v", err)
	}

	if err := restoreDatabase(backupPath, dbPath); err != nil {
		t.Fatalf("restore should succeed despite checkpoint error: %v", err)
	}
	t.Cleanup(database.Close)

	if !userExists(t, "keep-me") {
		t.Fatal("expected data restored")
	}
}

// restoreDatabase: when renaming the original database fails it should roll back and reopen the original.
func TestRestoreDatabaseRenameOriginalError(t *testing.T) {
	dbPath := initTestDB(t)
	insertUser(t, "survivor", "survivor@example.com")

	backupPath := filepath.Join(t.TempDir(), "any.db")
	if err := os.WriteFile(backupPath, []byte("not a real db"), 0644); err != nil {
		t.Fatalf("write dummy backup failed: %v", err)
	}

	// Occupy the rollback path with a non-empty directory so both os.Remove and os.Rename fail.
	rollbackDir := dbPath + ".restore.bak"
	if err := os.MkdirAll(rollbackDir, 0755); err != nil {
		t.Fatalf("mkdir rollback dir failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rollbackDir, "occupied"), []byte("x"), 0644); err != nil {
		t.Fatalf("populate rollback dir failed: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(rollbackDir) })

	err := restoreDatabase(backupPath, dbPath)
	if err == nil {
		t.Fatal("expected restore to fail when original rename fails")
	}
	t.Cleanup(database.Close)
	if !userExists(t, "survivor") {
		t.Fatal("original database must remain usable after failed rename")
	}
}

// The various error paths of copyFileSync.
func TestCopyFileSyncErrors(t *testing.T) {
	dir := t.TempDir()

	// Source file does not exist.
	if err := copyFileSync(filepath.Join(dir, "absent"), filepath.Join(dir, "out1")); err == nil {
		t.Fatal("expected error when source is missing")
	}

	// The destination is an existing directory and cannot be opened for writing.
	src := filepath.Join(dir, "src")
	if err := os.WriteFile(src, []byte("payload"), 0644); err != nil {
		t.Fatalf("write src failed: %v", err)
	}
	if err := copyFileSync(src, dir); err == nil {
		t.Fatal("expected error when destination is a directory")
	}

	// The source is a directory, so reading fails.
	if err := copyFileSync(t.TempDir(), filepath.Join(dir, "out2")); err == nil {
		t.Fatal("expected error when source is a directory")
	}
}
