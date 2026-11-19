package keychain

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Persistence implementation for non-macOS platforms: credentials are persisted as ciphertext and are never written to process environment variables.
// File and directory permissions are fixed at 0600 / 0700; read failures (corrupted file, decryption failure, insufficient permissions)
// always return an error, and the caller decides whether to treat it as "not configured".
const (
	keychainDirMode  os.FileMode = 0o700
	keychainFileMode os.FileMode = 0o600
	masterKeySize                = 32
)

// keychainRoot returns the credential storage root directory. SEASAGI_KEYCHAIN_DIR is only used for tests/portable deployments;
// the default is ~/.seasagi/keychain.
func keychainRoot() (string, error) {
	if v := strings.TrimSpace(os.Getenv("SEASAGI_KEYCHAIN_DIR")); v != "" {
		return v, nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".seasagi", "keychain"), nil
}

// entryFilePath uses the SHA-256 of keyID as the filename to avoid path traversal and special-character issues.
func entryFilePath(keyID string) (string, error) {
	root, err := keychainRoot()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(keyID))
	return filepath.Join(root, "entries", hex.EncodeToString(sum[:])+".bin"), nil
}

func masterKeyPath() (string, error) {
	root, err := keychainRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "master.key"), nil
}

// loadMasterKey only reads an existing master key; returns an error if it does not exist.
func loadMasterKey() ([]byte, error) {
	path, err := masterKeyPath()
	if err != nil {
		return nil, err
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read keychain master key: %w", err)
	}
	if len(key) != masterKeySize {
		return nil, fmt.Errorf("invalid keychain master key length: %d", len(key))
	}
	return key, nil
}

// loadOrCreateMasterKey reads the master key, generating and exclusively creating it with 0600 if absent.
func loadOrCreateMasterKey() ([]byte, error) {
	key, err := loadMasterKey()
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	root, err := keychainRoot()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, keychainDirMode); err != nil {
		return nil, fmt.Errorf("create keychain dir: %w", err)
	}

	key = make([]byte, masterKeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate keychain master key: %w", err)
	}

	path, err := masterKeyPath()
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, keychainFileMode)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return loadMasterKey()
		}
		return nil, fmt.Errorf("create keychain master key: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(key); err != nil {
		return nil, fmt.Errorf("write keychain master key: %w", err)
	}
	return key, nil
}

// encryptEntry encrypts a single credential with AES-256-GCM, using keyID as additional authenticated data
// to prevent ciphertext from being moved between entries.
func encryptEntry(keyID string, plaintext, masterKey []byte) ([]byte, error) {
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, fmt.Errorf("init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	return gcm.Seal(nonce, nonce, plaintext, []byte(keyID)), nil
}

func decryptEntry(keyID string, ciphertext, masterKey []byte) ([]byte, error) {
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, fmt.Errorf("init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init gcm: %w", err)
	}
	if len(ciphertext) < gcm.NonceSize() {
		return nil, fmt.Errorf("keychain entry is truncated")
	}
	nonce, sealed := ciphertext[:gcm.NonceSize()], ciphertext[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, sealed, []byte(keyID))
	if err != nil {
		return nil, fmt.Errorf("decrypt keychain entry: %w", err)
	}
	return plaintext, nil
}

// writeKeyFile writes atomically with 0600 permissions (temp file in the same directory + rename).
func writeKeyFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, keychainDirMode); err != nil {
		return fmt.Errorf("create keychain entry dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".entry-*")
	if err != nil {
		return fmt.Errorf("create temp keychain entry: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(keychainFileMode); err != nil {
		cleanup()
		return fmt.Errorf("chmod temp keychain entry: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write temp keychain entry: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync temp keychain entry: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close temp keychain entry: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("replace keychain entry: %w", err)
	}
	return nil
}

// fileStoreSave encrypts with AES-256-GCM before persisting.
func fileStoreSave(keyID, secret string) error {
	masterKey, err := loadOrCreateMasterKey()
	if err != nil {
		return err
	}
	ciphertext, err := encryptEntry(keyID, []byte(secret), masterKey)
	if err != nil {
		return err
	}
	path, err := entryFilePath(keyID)
	if err != nil {
		return err
	}
	return writeKeyFile(path, ciphertext)
}

// fileStoreGet reads and decrypts; any failure returns an error.
func fileStoreGet(keyID string) (string, error) {
	masterKey, err := loadMasterKey()
	if err != nil {
		return "", err
	}
	path, err := entryFilePath(keyID)
	if err != nil {
		return "", err
	}
	ciphertext, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read keychain entry %s: %w", keyID, err)
	}
	plaintext, err := decryptEntry(keyID, ciphertext, masterKey)
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

// fileStoreDelete deletes an entry; a missing entry is treated as success.
func fileStoreDelete(keyID string) error {
	path, err := entryFilePath(keyID)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete keychain entry %s: %w", keyID, err)
	}
	return nil
}
