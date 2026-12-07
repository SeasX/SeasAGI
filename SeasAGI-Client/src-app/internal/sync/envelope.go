package sync

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/keychain"
)

const (
	// syncEnvelopeVersion is the current signed-envelope version (v2 introduced AEAD encryption to avoid pushing plaintext credentials).
	syncEnvelopeVersion = "2"
	// syncEnvelopeLegacyVersion is the v1 envelope, which only has an HMAC signature and stays backward compatible on pull.
	syncEnvelopeLegacyVersion = "1"
	// syncEnvelopeAlgorithm is fixed to HMAC-SHA256; the client rejects other algorithms.
	syncEnvelopeAlgorithm = "hmac-sha256"
	// syncEnvelopeCipher: v2 envelopes always use AES-256-GCM.
	syncEnvelopeCipher = "aes-256-gcm"
	// syncEnvelopeMaxAge is the maximum validity of a v2 envelope; anything older is rejected (anti-replay/stale credentials).
	syncEnvelopeMaxAge = 30 * 24 * time.Hour
	// syncEnvelopeFutureSkew is the tolerated clock skew limit (an envelope's issuance time may lead the current time by at most this much).
	syncEnvelopeFutureSkew = 5 * time.Minute
	// syncEncryptionKeyInfo is the derivation context for the v2 encryption key, avoiding direct reuse of the signing key as the AES key.
	syncEncryptionKeyInfo = "seasagi-sync-encrypt-v2"
	// syncHMACEnv lets the user explicitly provide a sync key (multi-device sharing scenario); it has the highest priority.
	syncHMACEnv = "SEASAGI_SYNC_HMAC_KEY"
	// syncHMACSecretName stores the sync key in the system secure storage by default.
	syncHMACSecretName = "sync_hmac_key"
	// syncHMACKeyBytes is the length of an auto-generated key.
	syncHMACKeyBytes = 32
)

// syncKeychainGet/syncKeychainSave/syncRandRead default to the real implementations and can be replaced with in-memory fakes in tests,
// so unit tests do not touch the real OS keychain / entropy source; production behavior remains unchanged.
var (
	syncKeychainGet  = keychain.GetSecret
	syncKeychainSave = keychain.SaveSecret
	syncRandRead     = rand.Read
)

// signedEnvelope is the unified wrapper for remote config:
//   - v1: payload is the base64 of the raw JSON, signature is the HMAC-SHA256 (hex) over the raw payload bytes.
//   - v2: payload is the base64 of the AES-256-GCM ciphertext, nonce is the base64 of a random nonce,
//     signature is the HMAC-SHA256 (hex) over the canonical metadata string.
type signedEnvelope struct {
	Version   string `json:"version"`
	Algorithm string `json:"algorithm"`
	Cipher    string `json:"cipher,omitempty"`
	Nonce     string `json:"nonce,omitempty"`
	IssuedAt  int64  `json:"issued_at"`
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}

// syncKeyFromEnv reads the explicitly configured sync key.
func syncKeyFromEnv() string {
	return strings.TrimSpace(os.Getenv(syncHMACEnv))
}

// syncVerificationKey obtains a verification-only key. It returns an error when missing,
// and the caller must refuse to apply remote config (fail closed).
func syncVerificationKey() (string, error) {
	if key := syncKeyFromEnv(); key != "" {
		return key, nil
	}
	key, err := syncKeychainGet(syncHMACSecretName)
	if err != nil {
		return "", fmt.Errorf("cloud sync signing key unavailable: %w", err)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "", fmt.Errorf("cloud sync signing key is not configured; refusing to apply remote config")
	}
	return key, nil
}

// syncSigningKey obtains the push key; on first use it is auto-generated and written to system secure storage,
// ensuring it works out of the box and that pushed content can always be verified.
func syncSigningKey() (string, error) {
	if key := syncKeyFromEnv(); key != "" {
		return key, nil
	}
	if key, err := syncKeychainGet(syncHMACSecretName); err == nil && strings.TrimSpace(key) != "" {
		return strings.TrimSpace(key), nil
	}
	buf := make([]byte, syncHMACKeyBytes)
	if _, err := syncRandRead(buf); err != nil {
		return "", fmt.Errorf("generate cloud sync signing key: %w", err)
	}
	key := hex.EncodeToString(buf)
	if err := syncKeychainSave(syncHMACSecretName, key); err != nil {
		return "", fmt.Errorf("persist cloud sync signing key: %w", err)
	}
	return key, nil
}

// deriveSyncEncryptionKey derives a 32-byte AES-256 key from the sync key.
// It uses HKDF-style HMAC-SHA256(key, info) derivation, separating this use from signing.
func deriveSyncEncryptionKey(key string) []byte {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(syncEncryptionKeyInfo))
	return mac.Sum(nil)
}

// syncEnvelopeCanonical builds the canonical metadata string signed for a v2 envelope.
// It covers all metadata fields except signature; tampering with any field causes verification to fail.
func syncEnvelopeCanonical(version, algorithm, cipherName, nonce string, issuedAt int64, payload string) []byte {
	return []byte(version + "\n" + algorithm + "\n" + cipherName + "\n" + nonce + "\n" +
		strconv.FormatInt(issuedAt, 10) + "\n" + payload)
}

// sealSyncPayload wraps the raw config into a v2 encrypted signed envelope.
// The raw payload is first encrypted with AES-256-GCM, then the ciphertext is included in the signed canonical string,
// so reversible plaintext credentials never appear on the remote side.
func sealSyncPayload(payload []byte, key string) ([]byte, error) {
	if key == "" {
		return nil, fmt.Errorf("refusing to sync without a signing key")
	}
	block, err := aes.NewCipher(deriveSyncEncryptionKey(key))
	if err != nil {
		return nil, fmt.Errorf("init sync cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init sync AEAD: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := syncRandRead(nonce); err != nil {
		return nil, fmt.Errorf("generate sync nonce: %w", err)
	}
	ciphertext := gcm.Seal(nil, nonce, payload, nil)

	payloadB64 := base64.StdEncoding.EncodeToString(ciphertext)
	nonceB64 := base64.StdEncoding.EncodeToString(nonce)
	issuedAt := time.Now().Unix()

	canonical := syncEnvelopeCanonical(syncEnvelopeVersion, syncEnvelopeAlgorithm, syncEnvelopeCipher, nonceB64, issuedAt, payloadB64)
	env := signedEnvelope{
		Version:   syncEnvelopeVersion,
		Algorithm: syncEnvelopeAlgorithm,
		Cipher:    syncEnvelopeCipher,
		Nonce:     nonceB64,
		IssuedAt:  issuedAt,
		Payload:   payloadB64,
		Signature: NewHMACSigner(key).Sign(canonical),
	}
	return json.Marshal(env)
}

// openSyncPayload verifies the signature and decrypts in the v2 case, returning the raw config. Any parse/signature/decrypt error must be rejected.
func openSyncPayload(raw []byte, key string) ([]byte, error) {
	if key == "" {
		return nil, fmt.Errorf("refusing to apply remote config without a signing key")
	}
	var env signedEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("remote config is not a signed envelope: %w", err)
	}
	switch env.Version {
	case syncEnvelopeLegacyVersion:
		return openLegacySyncPayload(env, key)
	case syncEnvelopeVersion:
		return openEncryptedSyncPayload(env, key)
	default:
		return nil, fmt.Errorf("unsupported sync envelope version %q", env.Version)
	}
}

// openLegacySyncPayload verifies per v1 semantics: payload is the base64 of plaintext, the signature covers the plaintext, and issued_at is not checked.
func openLegacySyncPayload(env signedEnvelope, key string) ([]byte, error) {
	if !strings.EqualFold(env.Algorithm, syncEnvelopeAlgorithm) {
		return nil, fmt.Errorf("unsupported sync signature algorithm %q", env.Algorithm)
	}
	payload, err := base64.StdEncoding.DecodeString(env.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode sync payload: %w", err)
	}
	if !NewHMACSigner(key).Verify(payload, env.Signature) {
		return nil, fmt.Errorf("sync signature verification failed")
	}
	return payload, nil
}

// openEncryptedSyncPayload validates the v2 envelope metadata, signature, and age, then decrypts to restore the plaintext.
func openEncryptedSyncPayload(env signedEnvelope, key string) ([]byte, error) {
	if !strings.EqualFold(env.Algorithm, syncEnvelopeAlgorithm) {
		return nil, fmt.Errorf("unsupported sync signature algorithm %q", env.Algorithm)
	}
	if env.Cipher != syncEnvelopeCipher {
		return nil, fmt.Errorf("unsupported sync cipher %q", env.Cipher)
	}
	if env.IssuedAt <= 0 {
		return nil, fmt.Errorf("sync envelope missing issuance time")
	}
	issued := time.Unix(env.IssuedAt, 0)
	now := time.Now()
	if issued.After(now.Add(syncEnvelopeFutureSkew)) {
		return nil, fmt.Errorf("sync envelope issued in the future")
	}
	if now.Sub(issued) > syncEnvelopeMaxAge {
		return nil, fmt.Errorf("sync envelope expired")
	}

	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return nil, fmt.Errorf("decode sync nonce: %w", err)
	}

	canonical := syncEnvelopeCanonical(env.Version, env.Algorithm, env.Cipher, env.Nonce, env.IssuedAt, env.Payload)
	if !NewHMACSigner(key).Verify(canonical, env.Signature) {
		return nil, fmt.Errorf("sync signature verification failed")
	}

	ciphertext, err := base64.StdEncoding.DecodeString(env.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode sync payload: %w", err)
	}
	block, err := aes.NewCipher(deriveSyncEncryptionKey(key))
	if err != nil {
		return nil, fmt.Errorf("init sync cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init sync AEAD: %w", err)
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, fmt.Errorf("invalid sync nonce length %d", len(nonce))
	}
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt sync payload: %w", err)
	}
	return plaintext, nil
}
