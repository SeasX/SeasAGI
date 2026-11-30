package secure

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"os"
	"testing"
)

// encryptWithLegacyKey 按旧派生方式生成无前缀密文，用于验证升级兼容路径。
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

// 密钥过短时加密必须在派生前失败，避免使用弱密钥。
func TestEncryptString_RejectsShortKey(t *testing.T) {
	t.Setenv("SEASAGI_DATA_KEY", "short")
	if _, err := EncryptString("data"); err == nil {
		t.Fatal("expected error for short data key")
	}
}

// v2 密文在密钥过短时应返回派生错误。
func TestDecryptString_RejectsShortKeyForV2(t *testing.T) {
	t.Setenv("SEASAGI_DATA_KEY", "short")
	value := ciphertextV2Prefix + base64.StdEncoding.EncodeToString(make([]byte, 40))
	if _, err := DecryptString(value); err == nil {
		t.Fatal("expected error for short data key on v2 ciphertext")
	}
}

// 旧格式密文（无前缀）使用旧派生方式，密钥过短时同样返回错误。
func TestDecryptString_RejectsShortKeyForLegacy(t *testing.T) {
	t.Setenv("SEASAGI_DATA_KEY", "short")
	value := base64.StdEncoding.EncodeToString(make([]byte, 40))
	if _, err := DecryptString(value); err == nil {
		t.Fatal("expected error for short data key on legacy ciphertext")
	}
}

// 密文长度小于 nonce 长度时应返回固定的 invalid cipher text 错误。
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

// legacyDataKey 对空密钥必须拒绝。
func TestLegacyDataKey_EmptyRejected(t *testing.T) {
	if _, err := legacyDataKey(""); err == nil {
		t.Fatal("empty legacy key must be rejected")
	}
}

// 旧格式密文无法被 v2 密钥解开时应返回错误（而非明文）。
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
