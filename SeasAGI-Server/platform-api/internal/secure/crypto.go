package secure

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
)

// ciphertextV2Prefix marks new ciphertext encrypted with an HKDF-derived key.
// Legacy ciphertext has no prefix and keeps using the legacy derivation path so no data is lost on upgrade.
const ciphertextV2Prefix = "v2:"

func EncryptString(plain string) (string, error) {
	key, err := dataKey(os.Getenv("SEASAGI_DATA_KEY"))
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
	cipherText := gcm.Seal(iv, iv, []byte(plain), nil)
	return ciphertextV2Prefix + base64.StdEncoding.EncodeToString(cipherText), nil
}

func DecryptString(cipherValue string) (string, error) {
	raw := strings.TrimSpace(cipherValue)
	var key []byte
	if strings.HasPrefix(raw, ciphertextV2Prefix) {
		k, err := dataKey(os.Getenv("SEASAGI_DATA_KEY"))
		if err != nil {
			return "", err
		}
		key = k
		raw = strings.TrimPrefix(raw, ciphertextV2Prefix)
	} else {
		// Legacy ciphertext: keep using the old truncate/zero-pad derivation so existing credentials remain decryptable after upgrade.
		k, err := legacyDataKey(os.Getenv("SEASAGI_DATA_KEY"))
		if err != nil {
			return "", err
		}
		key = k
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", fmt.Errorf("invalid cipher text")
	}
	nonce, cipherBytes := data[:gcm.NonceSize()], data[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, cipherBytes, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// dataKey reads SEASAGI_DATA_KEY and derives a 32-byte AES key with HKDF-SHA256.
//
// The old implementation truncated to the first 32 bytes, wasting entropy beyond
// the key length and silently padding short passphrases; this now performs
// Extract + Expand per RFC 5869, with salt and info bound to the purpose to avoid
// cross-context reuse.
func dataKey(raw string) ([]byte, error) {
	if err := validateSecret(raw); err != nil {
		return nil, err
	}
	return hkdfSHA256(
		[]byte(strings.TrimSpace(raw)),
		[]byte("seasagi/data-key/salt/v1"),
		[]byte("seasagi/data-key/aes-gcm/v1"),
		32,
	), nil
}

// legacyDataKey preserves the pre-upgrade derivation semantics and is only used to decrypt legacy ciphertext.
func legacyDataKey(raw string) ([]byte, error) {
	if err := validateSecret(raw); err != nil {
		return nil, err
	}
	buf := make([]byte, 32)
	copy(buf, strings.TrimSpace(raw))
	return buf, nil
}

// validateSecret checks that the key exists and is at least 32 bytes long; an empty key is equivalent to a public key and must be rejected.
func validateSecret(raw string) error {
	key := strings.TrimSpace(raw)
	if key == "" {
		return fmt.Errorf("SEASAGI_DATA_KEY is required; refusing to use a built-in default key")
	}
	if len(key) < 32 {
		return fmt.Errorf("SEASAGI_DATA_KEY must be at least 32 bytes (got %d)", len(key))
	}
	return nil
}

// hkdfSHA256 implements RFC 5869 HKDF (Extract + Expand).
func hkdfSHA256(ikm, salt, info []byte, length int) []byte {
	extract := hmac.New(sha256.New, salt)
	extract.Write(ikm)
	prk := extract.Sum(nil)

	out := make([]byte, 0, length)
	var block []byte
	for counter := byte(1); len(out) < length; counter++ {
		expand := hmac.New(sha256.New, prk)
		expand.Write(block)
		expand.Write(info)
		expand.Write([]byte{counter})
		block = expand.Sum(nil)
		out = append(out, block...)
	}
	return out[:length]
}
