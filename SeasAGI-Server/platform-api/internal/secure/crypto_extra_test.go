package secure

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"os"
	"testing"
)

// encryptWithLegacyKey produces prefix-less ciphertext using the old derivation, to verify the upgrade compatibility path.
func encryptWithLegacyKey(plain, rawKey string) (string, error) {
	key, err := legacyDataKey(rawKey)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	iv := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(iv, iv, []byte(plain), nil)), nil
}

// With a too-short key, encryption must fail before derivation to avoid using a weak key.
func TestEncryptString_RejectsShortKey(t *testing.T) {
	t.Setenv("SEASAGI_DATA_KEY", "short")
	if _, err := EncryptString("data"); err == nil {
		t.Fatal("expected error for short data key")
	}
}

// v2 ciphertext should return a derivation error when the key is too short.
func TestDecryptString_RejectsShortKeyForV2(t *testing.T) {
	t.Setenv("SEASAGI_DATA_KEY", "short")
	value := ciphertextV2Prefix + base64.StdEncoding.EncodeToString(make([]byte, 40))
	if _, err := DecryptString(value); err == nil {
		t.Fatal("expected error for short data key on v2 ciphertext")
	}
}

// Legacy ciphertext (no prefix) uses the old derivation and likewise fails when the key is too short.
func TestDecryptString_RejectsShortKeyForLegacy(t *testing.T) {
	t.Setenv("SEASAGI_DATA_KEY", "short")
	value := base64.StdEncoding.EncodeToString(make([]byte, 40))
	if _, err := DecryptString(value); err == nil {
		t.Fatal("expected error for short data key on legacy ciphertext")
	}
}

// Ciphertext shorter than the nonce length should return the fixed invalid cipher text error.
func TestDecryptString_TooShortCiphertext(t *testing.T) {
	value := ciphertextV2Prefix + base64.StdEncoding.EncodeToString([]byte{1, 2, 3})
	_, err := DecryptString(value)
	if err == nil {
		t.Fatal("expected error for short ciphertext")
	}
	if err.Error() != "invalid cipher text" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// legacyDataKey must reject an empty key.
func TestLegacyDataKey_EmptyRejected(t *testing.T) {
	if _, err := legacyDataKey(""); err == nil {
		t.Fatal("empty legacy key must be rejected")
	}
}

// Legacy ciphertext that a v2 key cannot decrypt should return an error (not plaintext).
func TestDecryptString_LegacyCiphertextWrongKey(t *testing.T) {
	t.Setenv("SEASAGI_DATA_KEY", "key-1111111111111111111111111111111")
	legacy, err := encryptWithLegacyKey("legacy payload", os.Getenv("SEASAGI_DATA_KEY"))
	if err != nil {
		t.Fatalf("encryptWithLegacyKey failed: %v", err)
	}
	t.Setenv("SEASAGI_DATA_KEY", "key-2222222222222222222222222222222")
	if _, err := DecryptString(legacy); err == nil {
		t.Fatal("expected decryption failure with a different key")
	}
}
