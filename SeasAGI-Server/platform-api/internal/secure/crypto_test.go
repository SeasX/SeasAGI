package secure

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"os"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	// The data key no longer has a built-in default value; tests inject a fixed key.
	if os.Getenv("SEASAGI_DATA_KEY") == "" {
		os.Setenv("SEASAGI_DATA_KEY", "test-only-seasagi-data-key-32bytes!")
	}
	os.Exit(m.Run())
}

func TestEncryptString_ReturnsNonEmptyBase64(t *testing.T) {
	result, err := EncryptString("hello")
	if err != nil {
		t.Fatalf("EncryptString failed: %v", err)
	}
	if result == "" {
		t.Fatal("EncryptString returned empty string")
	}
	// Verify it's versioned and valid base64
	if !strings.HasPrefix(result, ciphertextV2Prefix) {
		t.Fatalf("ciphertext missing %q prefix: %q", ciphertextV2Prefix, result)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(result, ciphertextV2Prefix))
	if err != nil {
		t.Fatalf("EncryptString returned invalid base64: %v", err)
	}
	if len(decoded) == 0 {
		t.Fatal("EncryptString returned base64 with empty decoded content")
	}
}

func TestDecryptString_RoundTrip(t *testing.T) {
	plaintext := "hello, world!"
	encrypted, err := EncryptString(plaintext)
	if err != nil {
		t.Fatalf("EncryptString failed: %v", err)
	}
	decrypted, err := DecryptString(encrypted)
	if err != nil {
		t.Fatalf("DecryptString failed: %v", err)
	}
	if decrypted != plaintext {
		t.Fatalf("round-trip mismatch: got %q, want %q", decrypted, plaintext)
	}
}

func TestEncryptString_ProducesDifferentCiphertexts(t *testing.T) {
	plaintext := "same text"
	result1, err := EncryptString(plaintext)
	if err != nil {
		t.Fatalf("first EncryptString failed: %v", err)
	}
	result2, err := EncryptString(plaintext)
	if err != nil {
		t.Fatalf("second EncryptString failed: %v", err)
	}
	if result1 == result2 {
		t.Fatal("EncryptString produced same ciphertext twice; expected different nonce each time")
	}
}

func TestDecryptString_WrongKey(t *testing.T) {
	plaintext := "secret message"
	encrypted, err := EncryptString(plaintext)
	if err != nil {
		t.Fatalf("EncryptString failed: %v", err)
	}

	// Set a different key and try to decrypt
	t.Setenv("SEASAGI_DATA_KEY", "a-different-32-byte-key-for-testing!")
	_, err = DecryptString(encrypted)
	if err == nil {
		t.Fatal("DecryptString with wrong key should return error, got nil")
	}
}

func TestDecryptString_InvalidBase64(t *testing.T) {
	_, err := DecryptString("not-valid-base64!!!")
	if err == nil {
		t.Fatal("DecryptString with invalid base64 should return error, got nil")
	}
}

func TestDecryptString_TamperedCiphertext(t *testing.T) {
	plaintext := "tamper test"
	encrypted, err := EncryptString(plaintext)
	if err != nil {
		t.Fatalf("EncryptString failed: %v", err)
	}

	// Decode, tamper with the ciphertext bytes, re-encode
	data, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(encrypted, ciphertextV2Prefix))
	tampered := make([]byte, len(data))
	copy(tampered, data)
	// Flip a bit in the ciphertext portion (after the nonce)
	if len(tampered) > 12 {
		tampered[12] ^= 0xFF
	}
	tamperedEncoded := ciphertextV2Prefix + base64.StdEncoding.EncodeToString(tampered)

	_, err = DecryptString(tamperedEncoded)
	if err == nil {
		t.Fatal("DecryptString with tampered ciphertext should return error, got nil")
	}
}

func TestDataKey_Empty(t *testing.T) {
	if _, err := dataKey(""); err == nil {
		t.Fatal("empty key must return an error instead of a built-in default")
	}
}

func TestDataKey_ShortKey(t *testing.T) {
	shortKey := "short"
	if _, err := dataKey(shortKey); err == nil {
		t.Fatal("short key must be rejected")
	}
}

func TestDataKey_Derives32Bytes(t *testing.T) {
	key32 := "abcdefghijklmnopqrstuvwxyz123456" // exactly 32 bytes
	result, err := dataKey(key32)
	if err != nil {
		t.Fatalf("dataKey failed: %v", err)
	}
	if len(result) != 32 {
		t.Fatalf("expected 32 bytes, got %d", len(result))
	}
	// The HKDF result must not equal the raw passphrase, to avoid using it directly as an AES key.
	if string(result) == key32 {
		t.Fatal("derived key must differ from the raw secret")
	}
}

func TestDataKey_LongKeyUsesAllEntropy(t *testing.T) {
	longKey := "this-is-a-very-long-key-that-exceeds-thirty-two-bytes-for-testing"
	result, err := dataKey(longKey)
	if err != nil {
		t.Fatalf("dataKey failed: %v", err)
	}
	if len(result) != 32 {
		t.Fatalf("expected 32 bytes, got %d", len(result))
	}
	// It differs from the old truncation result, showing that entropy beyond the first 32 bytes also contributes to derivation.
	if string(result) == longKey[:32] {
		t.Fatal("derived key must not be a plain truncation of the secret")
	}
}

func TestDataKey_Deterministic(t *testing.T) {
	input := "some-key-0123456789abcdefghijklmnop"
	r1, err := dataKey(input)
	if err != nil {
		t.Fatalf("dataKey failed: %v", err)
	}
	r2, err := dataKey(input)
	if err != nil {
		t.Fatalf("dataKey failed: %v", err)
	}
	if len(r1) != len(r2) {
		t.Fatal("dataKey produced different lengths for same input")
	}
	for i := range r1 {
		if r1[i] != r2[i] {
			t.Fatalf("dataKey produced different value at byte %d", i)
		}
	}
}

func TestEncryptDecrypt_CustomEnvVar(t *testing.T) {
	customKey := "my-custom-32-byte-key-abcdefghijk!"
	t.Setenv("SEASAGI_DATA_KEY", customKey)

	plaintext := "custom env key test"
	encrypted, err := EncryptString(plaintext)
	if err != nil {
		t.Fatalf("EncryptString with custom key failed: %v", err)
	}
	decrypted, err := DecryptString(encrypted)
	if err != nil {
		t.Fatalf("DecryptString with custom key failed: %v", err)
	}
	if decrypted != plaintext {
		t.Fatalf("round-trip with custom key: got %q, want %q", decrypted, plaintext)
	}
}

func TestEncryptDecrypt_SpecialCharacters(t *testing.T) {
	plaintext := "Hello, 世界! 🌍 $pecial @#$% ^&*()"
	encrypted, err := EncryptString(plaintext)
	if err != nil {
		t.Fatalf("EncryptString with special chars failed: %v", err)
	}
	decrypted, err := DecryptString(encrypted)
	if err != nil {
		t.Fatalf("DecryptString with special chars failed: %v", err)
	}
	if decrypted != plaintext {
		t.Fatalf("special chars round-trip: got %q, want %q", decrypted, plaintext)
	}
}

// Test that a missing key is rejected instead of falling back to a default.
func TestEncryptDecrypt_DefaultKey(t *testing.T) {
	t.Setenv("SEASAGI_DATA_KEY", "")

	if _, err := EncryptString("default key test"); err == nil {
		t.Fatal("EncryptString without SEASAGI_DATA_KEY must return an error")
	}
}

// Test that the env var is actually read (not using a cached value)
func TestEncryptDecrypt_DifferentEnvKeys(t *testing.T) {
	key1 := "key-1111111111111111111111111111111" // 32 bytes
	key2 := "key-2222222222222222222222222222222" // 32 bytes

	t.Setenv("SEASAGI_DATA_KEY", key1)
	plaintext := "cross-key test"
	encrypted, err := EncryptString(plaintext)
	if err != nil {
		t.Fatalf("EncryptString with key1 failed: %v", err)
	}
	// Decrypt with key1 should succeed
	_, err = DecryptString(encrypted)
	if err != nil {
		t.Fatalf("DecryptString with key1 failed: %v", err)
	}

	// Decrypt with key2 should fail
	t.Setenv("SEASAGI_DATA_KEY", key2)
	_, err = DecryptString(encrypted)
	if err == nil {
		t.Fatal("DecryptString with different key should return error, got nil")
	}
}

func TestEncryptString_EmptyString(t *testing.T) {
	encrypted, err := EncryptString("")
	if err != nil {
		t.Fatalf("EncryptString with empty string failed: %v", err)
	}
	decrypted, err := DecryptString(encrypted)
	if err != nil {
		t.Fatalf("DecryptString of empty string ciphertext failed: %v", err)
	}
	if decrypted != "" {
		t.Fatalf("empty string round-trip: got %q, want empty string", decrypted)
	}
}

// Test that the env var reading is not cached across calls
func TestEncryptDecrypt_EnvVarChanged(t *testing.T) {
	// Set env var to key1, encrypt
	os.Setenv("SEASAGI_DATA_KEY", "key-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	plaintext := "env change test"
	encrypted, err := EncryptString(plaintext)
	if err != nil {
		t.Fatalf("EncryptString failed: %v", err)
	}

	// Change env var to key2, decrypt should fail
	os.Setenv("SEASAGI_DATA_KEY", "key-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	_, err = DecryptString(encrypted)
	if err == nil {
		t.Fatal("DecryptString after env var change should return error, got nil")
	}
}

// Legacy ciphertext (without the v2: prefix) must still decrypt with the legacy derivation so no data is lost on upgrade.
func TestDecryptString_LegacyCiphertext(t *testing.T) {
	key, err := legacyDataKey(os.Getenv("SEASAGI_DATA_KEY"))
	if err != nil {
		t.Fatalf("legacyDataKey failed: %v", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("aes.NewCipher failed: %v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("cipher.NewGCM failed: %v", err)
	}
	iv := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		t.Fatalf("rand.Read failed: %v", err)
	}
	legacy := base64.StdEncoding.EncodeToString(gcm.Seal(iv, iv, []byte("legacy secret"), nil))
	plain, err := DecryptString(legacy)
	if err != nil {
		t.Fatalf("DecryptString legacy failed: %v", err)
	}
	if plain != "legacy secret" {
		t.Fatalf("legacy round-trip = %q", plain)
	}
}
