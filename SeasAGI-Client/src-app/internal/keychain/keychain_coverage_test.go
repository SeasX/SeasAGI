package keychain

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeStore is an in-memory replacement for the platform keychain backend.
type fakeStore struct {
	entries   map[string]string
	getErr    error
	saveErr   error
	deleteErr error
}

func (f *fakeStore) get(keyID string) (string, error) {
	if f.getErr != nil {
		return "", f.getErr
	}
	return f.entries[keyID], nil
}

func (f *fakeStore) save(keyID, secret string) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	f.entries[keyID] = secret
	return nil
}

func (f *fakeStore) delete(keyID string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	delete(f.entries, keyID)
	return nil
}

// withFakePlatform swaps the injectable platform backend and restores it afterwards,
// so tests never touch the real OS keychain.
func withFakePlatform(t *testing.T) *fakeStore {
	t.Helper()
	f := &fakeStore{entries: map[string]string{}}
	origGet, origSave, origDelete := platformGetFunc, platformSaveFunc, platformDeleteFunc
	platformGetFunc = f.get
	platformSaveFunc = f.save
	platformDeleteFunc = f.delete
	t.Cleanup(func() {
		platformGetFunc, platformSaveFunc, platformDeleteFunc = origGet, origSave, origDelete
	})
	return f
}

func TestGetOrCreateAccessTokenExisting(t *testing.T) {
	f := withFakePlatform(t)
	f.entries[accessTokenKey] = "existing-token"

	got, err := GetOrCreateAccessToken()
	if err != nil {
		t.Fatalf("GetOrCreateAccessToken: %v", err)
	}
	if got != "existing-token" {
		t.Fatalf("got %q, want existing-token", got)
	}
}

func TestGetOrCreateAccessTokenGeneratesAndPersists(t *testing.T) {
	f := withFakePlatform(t)

	first, err := GetOrCreateAccessToken()
	if err != nil {
		t.Fatalf("GetOrCreateAccessToken: %v", err)
	}
	if len(first) != tokenLength {
		t.Fatalf("token length = %d, want %d", len(first), tokenLength)
	}
	if f.entries[accessTokenKey] != first {
		t.Fatal("generated token was not persisted")
	}

	second, err := GetOrCreateAccessToken()
	if err != nil {
		t.Fatalf("second GetOrCreateAccessToken: %v", err)
	}
	if second != first {
		t.Fatalf("expected stable token %q, got %q", first, second)
	}
}

func TestGetOrCreateAccessTokenSaveError(t *testing.T) {
	f := withFakePlatform(t)
	f.saveErr = errors.New("save failed")

	if _, err := GetOrCreateAccessToken(); err == nil {
		t.Fatal("expected save error")
	}
}

func TestGetAccessToken(t *testing.T) {
	f := withFakePlatform(t)
	f.entries[accessTokenKey] = "tok"

	got, err := GetAccessToken()
	if err != nil || got != "tok" {
		t.Fatalf("GetAccessToken = %q, %v", got, err)
	}

	f.getErr = errors.New("read failed")
	if _, err := GetAccessToken(); err == nil {
		t.Fatal("expected read error")
	}
}

func TestGetMaskedAccessToken(t *testing.T) {
	f := withFakePlatform(t)

	f.entries[accessTokenKey] = "0123456789ab"
	got, err := GetMaskedAccessToken()
	if err != nil {
		t.Fatalf("GetMaskedAccessToken: %v", err)
	}
	if got != "0123••••89ab" {
		t.Fatalf("masked = %q, want %q", got, "0123••••89ab")
	}

	f.entries[accessTokenKey] = "short"
	got, err = GetMaskedAccessToken()
	if err != nil || got != "short" {
		t.Fatalf("short masked = %q, %v", got, err)
	}

	f.getErr = errors.New("read failed")
	if _, err := GetMaskedAccessToken(); err == nil {
		t.Fatal("expected read error")
	}
}

func TestResetAccessToken(t *testing.T) {
	f := withFakePlatform(t)
	f.entries[accessTokenKey] = "old-token"

	got, err := ResetAccessToken()
	if err != nil {
		t.Fatalf("ResetAccessToken: %v", err)
	}
	if got == "old-token" || len(got) != tokenLength {
		t.Fatalf("unexpected reset token %q", got)
	}
	if f.entries[accessTokenKey] != got {
		t.Fatal("reset token was not persisted")
	}

	f.saveErr = errors.New("save failed")
	if _, err := ResetAccessToken(); err == nil {
		t.Fatal("expected save error")
	}
}

func TestPlatformTokenLifecycle(t *testing.T) {
	f := withFakePlatform(t)

	if err := SavePlatformToken("platform-token"); err != nil {
		t.Fatalf("SavePlatformToken: %v", err)
	}
	got, err := GetPlatformToken()
	if err != nil || got != "platform-token" {
		t.Fatalf("GetPlatformToken = %q, %v", got, err)
	}

	if err := ClearPlatformToken(); err != nil {
		t.Fatalf("ClearPlatformToken: %v", err)
	}
	if _, ok := f.entries[platformTokenKey]; ok {
		t.Fatal("platform token was not cleared")
	}

	// ClearPlatformToken swallows delete errors by design.
	f.deleteErr = errors.New("delete failed")
	if err := ClearPlatformToken(); err != nil {
		t.Fatalf("ClearPlatformToken should ignore delete errors, got %v", err)
	}

	f.saveErr = errors.New("save failed")
	if err := SavePlatformToken("x"); err == nil {
		t.Fatal("expected save error")
	}
	f.getErr = errors.New("read failed")
	if _, err := GetPlatformToken(); err == nil {
		t.Fatal("expected read error")
	}
}

func TestChannelKeyLifecycle(t *testing.T) {
	f := withFakePlatform(t)

	if err := SaveChannelKey("ch1", "api-key"); err != nil {
		t.Fatalf("SaveChannelKey: %v", err)
	}
	if f.entries["channel_ch1"] != "api-key" {
		t.Fatal("channel key not stored under expected key")
	}
	got, err := GetChannelKey("ch1")
	if err != nil || got != "api-key" {
		t.Fatalf("GetChannelKey = %q, %v", got, err)
	}
	if err := DeleteChannelKey("ch1"); err != nil {
		t.Fatalf("DeleteChannelKey: %v", err)
	}
	if _, ok := f.entries["channel_ch1"]; ok {
		t.Fatal("channel key was not deleted")
	}

	f.saveErr = errors.New("save failed")
	if err := SaveChannelKey("ch2", "v"); err == nil {
		t.Fatal("expected save error")
	}
	f.getErr = errors.New("read failed")
	if _, err := GetChannelKey("ch2"); err == nil {
		t.Fatal("expected read error")
	}
	f.deleteErr = errors.New("delete failed")
	if err := DeleteChannelKey("ch2"); err == nil {
		t.Fatal("expected delete error")
	}
}

func TestChannelKeysLifecycle(t *testing.T) {
	f := withFakePlatform(t)

	// Empty input is a no-op.
	if err := SaveChannelKeys("c1", nil); err != nil {
		t.Fatalf("SaveChannelKeys(nil): %v", err)
	}
	if _, ok := f.entries["channel_keys_c1"]; ok {
		t.Fatal("empty key list should not be persisted")
	}

	if err := SaveChannelKeys("c1", []string{"a", "b"}); err != nil {
		t.Fatalf("SaveChannelKeys: %v", err)
	}
	keys, err := GetChannelKeys("c1")
	if err != nil {
		t.Fatalf("GetChannelKeys: %v", err)
	}
	if len(keys) != 2 || keys[0] != "a" || keys[1] != "b" {
		t.Fatalf("GetChannelKeys = %v", keys)
	}

	if err := DeleteChannelKeys("c1"); err != nil {
		t.Fatalf("DeleteChannelKeys: %v", err)
	}
	if _, ok := f.entries["channel_keys_c1"]; ok {
		t.Fatal("channel keys were not deleted")
	}

	// Unset entry returns (nil, nil).
	keys, err = GetChannelKeys("missing")
	if err != nil || keys != nil {
		t.Fatalf("GetChannelKeys(missing) = %v, %v", keys, err)
	}

	// Invalid JSON returns an error.
	f.entries["channel_keys_bad"] = "{not-json"
	if _, err := GetChannelKeys("bad"); err == nil {
		t.Fatal("expected JSON parse error")
	}

	f.getErr = errors.New("read failed")
	if _, err := GetChannelKeys("c1"); err == nil {
		t.Fatal("expected read error")
	}
	f.saveErr = errors.New("save failed")
	if err := SaveChannelKeys("c1", []string{"a"}); err == nil {
		t.Fatal("expected save error")
	}
	f.deleteErr = errors.New("delete failed")
	if err := DeleteChannelKeys("c1"); err == nil {
		t.Fatal("expected delete error")
	}
}

func TestSecretLifecycle(t *testing.T) {
	f := withFakePlatform(t)

	if err := SaveSecret("", "v"); err == nil {
		t.Fatal("empty secret name must be rejected")
	}
	if _, err := GetSecret(""); err == nil {
		t.Fatal("empty secret name must be rejected on read")
	}

	if err := SaveSecret("node", "s3cr3t"); err != nil {
		t.Fatalf("SaveSecret: %v", err)
	}
	if f.entries["secret_node"] != "s3cr3t" {
		t.Fatal("secret not stored under expected key")
	}
	got, err := GetSecret("node")
	if err != nil || got != "s3cr3t" {
		t.Fatalf("GetSecret = %q, %v", got, err)
	}
	if err := DeleteSecret("node"); err != nil {
		t.Fatalf("DeleteSecret: %v", err)
	}
	if _, ok := f.entries["secret_node"]; ok {
		t.Fatal("secret was not deleted")
	}

	f.saveErr = errors.New("save failed")
	if err := SaveSecret("node", "v"); err == nil {
		t.Fatal("expected save error")
	}
	f.getErr = errors.New("read failed")
	if _, err := GetSecret("node"); err == nil {
		t.Fatal("expected read error")
	}
	f.deleteErr = errors.New("delete failed")
	if err := DeleteSecret("node"); err == nil {
		t.Fatal("expected delete error")
	}
}

// --- filestore.go coverage -------------------------------------------------

func TestKeychainRootDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SEASAGI_KEYCHAIN_DIR", "")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	got, err := keychainRoot()
	if err != nil {
		t.Fatalf("keychainRoot: %v", err)
	}
	want := filepath.Join(home, ".seasagi", "keychain")
	if got != want {
		t.Fatalf("keychainRoot = %q, want %q", got, want)
	}
}

func TestKeychainRootTrimsWhitespace(t *testing.T) {
	t.Setenv("SEASAGI_KEYCHAIN_DIR", "  "+t.TempDir()+"  ")

	got, err := keychainRoot()
	if err != nil {
		t.Fatalf("keychainRoot: %v", err)
	}
	if strings.TrimSpace(got) != got {
		t.Fatalf("keychainRoot did not trim whitespace: %q", got)
	}
}

func TestKeychainRootHomeError(t *testing.T) {
	t.Setenv("SEASAGI_KEYCHAIN_DIR", "")
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("HOMEDRIVE", "")
	t.Setenv("HOMEPATH", "")

	if _, err := keychainRoot(); err == nil {
		t.Fatal("expected home resolution error")
	}
	if _, err := masterKeyPath(); err == nil {
		t.Fatal("expected masterKeyPath error")
	}
	if _, err := entryFilePath("x"); err == nil {
		t.Fatal("expected entryFilePath error")
	}
}

func TestLoadMasterKeyErrors(t *testing.T) {
	// Missing master key.
	setupKeychainDir(t)
	if _, err := loadMasterKey(); err == nil {
		t.Fatal("expected error for missing master key")
	}

	// Wrong master key length.
	dir := setupKeychainDir(t)
	if err := os.WriteFile(filepath.Join(dir, "master.key"), []byte("short"), keychainFileMode); err != nil {
		t.Fatalf("write master key: %v", err)
	}
	if _, err := loadMasterKey(); err == nil {
		t.Fatal("expected error for invalid master key length")
	}
	if _, err := loadOrCreateMasterKey(); err == nil {
		t.Fatal("loadOrCreateMasterKey must propagate invalid key errors")
	}
}

func TestLoadMasterKeyRootError(t *testing.T) {
	t.Setenv("SEASAGI_KEYCHAIN_DIR", "")
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("HOMEDRIVE", "")
	t.Setenv("HOMEPATH", "")

	if _, err := loadMasterKey(); err == nil {
		t.Fatal("expected keychain root error")
	}
}

func TestLoadOrCreateMasterKeyExisting(t *testing.T) {
	setupKeychainDir(t)

	first, err := loadOrCreateMasterKey()
	if err != nil {
		t.Fatalf("first loadOrCreateMasterKey: %v", err)
	}
	second, err := loadOrCreateMasterKey()
	if err != nil {
		t.Fatalf("second loadOrCreateMasterKey: %v", err)
	}
	if string(first) != string(second) {
		t.Fatal("expected the persisted master key to be reused")
	}
}

func TestLoadOrCreateMasterKeyExistingFileRace(t *testing.T) {
	dir := setupKeychainDir(t)
	// A dangling symlink makes the initial read fail with ErrNotExist while the
	// exclusive create fails with ErrExist, exercising the fallback reload path.
	if err := os.Symlink(filepath.Join(dir, "missing-target"), filepath.Join(dir, "master.key")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := loadOrCreateMasterKey(); err == nil {
		t.Fatal("expected reload error for dangling master key symlink")
	}
}

func TestLoadOrCreateMasterKeyMkdirError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod read-only directories do not block writes on Windows")
	}
	parent := t.TempDir()
	root := filepath.Join(parent, "kc")
	if err := os.Chmod(parent, 0o500); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
	t.Setenv("SEASAGI_KEYCHAIN_DIR", root)

	if _, err := loadOrCreateMasterKey(); err == nil {
		t.Fatal("expected mkdir error")
	}
}

func TestLoadOrCreateMasterKeyCreateError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod read-only directories do not block writes on Windows")
	}
	root := filepath.Join(t.TempDir(), "kc")
	if err := os.MkdirAll(root, 0o500); err != nil {
		t.Fatalf("mkdir root: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o700) })
	t.Setenv("SEASAGI_KEYCHAIN_DIR", root)

	if _, err := loadOrCreateMasterKey(); err == nil {
		t.Fatal("expected master key create error")
	}
}

func TestEncryptDecryptEntryInvalidKey(t *testing.T) {
	bad := []byte("short")

	if _, err := encryptEntry("k", []byte("v"), bad); err == nil {
		t.Fatal("encryptEntry must reject an invalid key size")
	}
	if _, err := decryptEntry("k", []byte("v"), bad); err == nil {
		t.Fatal("decryptEntry must reject an invalid key size")
	}
}

func TestDecryptEntryTruncated(t *testing.T) {
	key := make([]byte, masterKeySize)
	if _, err := decryptEntry("k", []byte("abc"), key); err == nil {
		t.Fatal("decryptEntry must reject truncated ciphertext")
	}
}

func TestFileStoreGetTruncatedEntry(t *testing.T) {
	setupKeychainDir(t)
	if err := fileStoreSave("trunc", "value"); err != nil {
		t.Fatalf("fileStoreSave: %v", err)
	}
	path, err := entryFilePath("trunc")
	if err != nil {
		t.Fatalf("entryFilePath: %v", err)
	}
	if err := os.WriteFile(path, []byte("abc"), keychainFileMode); err != nil {
		t.Fatalf("overwrite entry: %v", err)
	}
	if _, err := fileStoreGet("trunc"); err == nil {
		t.Fatal("expected decryption error for truncated entry")
	}
}

func TestFileStoreSaveBadMasterKey(t *testing.T) {
	dir := setupKeychainDir(t)
	if err := os.WriteFile(filepath.Join(dir, "master.key"), []byte("short"), keychainFileMode); err != nil {
		t.Fatalf("write master key: %v", err)
	}
	if err := fileStoreSave("k", "v"); err == nil {
		t.Fatal("expected error for invalid master key")
	}
}

func TestFileStoreDeleteNonNotExistError(t *testing.T) {
	setupKeychainDir(t)
	path, err := entryFilePath("dir-entry")
	if err != nil {
		t.Fatalf("entryFilePath: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(path, "child"), keychainDirMode); err != nil {
		t.Fatalf("mkdir entry: %v", err)
	}
	if err := fileStoreDelete("dir-entry"); err == nil {
		t.Fatal("expected error deleting a non-empty directory entry")
	}
}

func TestFileStoreSaveRenameError(t *testing.T) {
	setupKeychainDir(t)
	path, err := entryFilePath("rename")
	if err != nil {
		t.Fatalf("entryFilePath: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(path, "child"), keychainDirMode); err != nil {
		t.Fatalf("mkdir entry: %v", err)
	}
	if err := fileStoreSave("rename", "v"); err == nil {
		t.Fatal("expected rename error when entry path is a non-empty directory")
	}
}

func TestWriteKeyFileMkdirError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), keychainFileMode); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if err := writeKeyFile(filepath.Join(file, "sub", "entry"), []byte("data")); err == nil {
		t.Fatal("expected mkdir error")
	}
}

func TestWriteKeyFileCreateTempError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod read-only directories do not block writes on Windows")
	}
	dir := filepath.Join(t.TempDir(), "readonly")
	if err := os.MkdirAll(dir, 0o500); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if err := writeKeyFile(filepath.Join(dir, "entry"), []byte("data")); err == nil {
		t.Fatal("expected temp file creation error")
	}
}

func TestFileStoreDeleteEntryPathError(t *testing.T) {
	t.Setenv("SEASAGI_KEYCHAIN_DIR", "")
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("HOMEDRIVE", "")
	t.Setenv("HOMEPATH", "")

	if err := fileStoreDelete("x"); err == nil {
		t.Fatal("expected entryFilePath error")
	}
}
