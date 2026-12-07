package sync

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// withFakeSyncKeychain replaces keychain access with an in-memory fake, avoiding unit tests touching the real OS keychain; automatically restored after the test.
func withFakeSyncKeychain(t *testing.T, entries map[string]string, getErr, saveErr error) {
	t.Helper()
	origGet, origSave := syncKeychainGet, syncKeychainSave
	syncKeychainGet = func(name string) (string, error) {
		if getErr != nil {
			return "", getErr
		}
		return entries[name], nil
	}
	syncKeychainSave = func(name, value string) error {
		if saveErr != nil {
			return saveErr
		}
		entries[name] = value
		return nil
	}
	t.Cleanup(func() {
		syncKeychainGet, syncKeychainSave = origGet, origSave
	})
}

// withFailingRand makes the random source read fail, used to cover the entropy source error branch; automatically restored after the test.
func withFailingRand(t *testing.T) {
	t.Helper()
	orig := syncRandRead
	syncRandRead = func(b []byte) (int, error) { return 0, errors.New("no entropy") }
	t.Cleanup(func() { syncRandRead = orig })
}

// sealedEnv builds a valid v2 envelope structure for tamper testing.
func sealedEnv(t *testing.T, key string) signedEnvelope {
	t.Helper()
	sealed, err := sealSyncPayload([]byte(`{"k":"v"}`), key)
	if err != nil {
		t.Fatalf("sealSyncPayload: %v", err)
	}
	var env signedEnvelope
	if err := json.Unmarshal(sealed, &env); err != nil {
		t.Fatalf("parse envelope: %v", err)
	}
	return env
}

// signEnvelope re-signs and serializes the envelope with the given key, ensuring the failure cause is not a signature error.
func signEnvelope(env signedEnvelope, key string) []byte {
	env.Signature = NewHMACSigner(key).Sign(
		syncEnvelopeCanonical(env.Version, env.Algorithm, env.Cipher, env.Nonce, env.IssuedAt, env.Payload))
	raw, _ := json.Marshal(env)
	return raw
}

// --- Sync key management ---

func TestSyncVerificationKeyFromEnv(t *testing.T) {
	t.Setenv(syncHMACEnv, " env-key ")
	key, err := syncVerificationKey()
	if err != nil {
		t.Fatal(err)
	}
	if key != "env-key" {
		t.Fatalf("应返回去空白后的环境变量密钥，实际 %q", key)
	}
}

func TestSyncVerificationKeyFromKeychain(t *testing.T) {
	t.Setenv(syncHMACEnv, "")
	withFakeSyncKeychain(t, map[string]string{syncHMACSecretName: "  kc-key  "}, nil, nil)

	key, err := syncVerificationKey()
	if err != nil {
		t.Fatal(err)
	}
	if key != "kc-key" {
		t.Fatalf("应返回去空白后的密钥库密钥，实际 %q", key)
	}
}

func TestSyncVerificationKeyKeychainError(t *testing.T) {
	t.Setenv(syncHMACEnv, "")
	withFakeSyncKeychain(t, nil, errors.New("storage failure"), nil)

	if _, err := syncVerificationKey(); err == nil {
		t.Fatal("密钥库读取失败应返回错误")
	}
}

func TestSyncVerificationKeyEmpty(t *testing.T) {
	t.Setenv(syncHMACEnv, "")
	withFakeSyncKeychain(t, map[string]string{syncHMACSecretName: "   "}, nil, nil)

	if _, err := syncVerificationKey(); err == nil {
		t.Fatal("密钥为空时应拒绝验证")
	}
}

func TestSyncSigningKeyFromEnv(t *testing.T) {
	t.Setenv(syncHMACEnv, "env-sign")
	key, err := syncSigningKey()
	if err != nil {
		t.Fatal(err)
	}
	if key != "env-sign" {
		t.Fatalf("应返回环境变量密钥，实际 %q", key)
	}
}

func TestSyncSigningKeyFromKeychain(t *testing.T) {
	t.Setenv(syncHMACEnv, "")
	withFakeSyncKeychain(t, map[string]string{syncHMACSecretName: " existing-key "}, nil, nil)

	key, err := syncSigningKey()
	if err != nil {
		t.Fatal(err)
	}
	if key != "existing-key" {
		t.Fatalf("应返回去空白后的密钥库密钥，实际 %q", key)
	}
}

func TestSyncSigningKeyGeneratesAndPersists(t *testing.T) {
	t.Setenv(syncHMACEnv, "")
	entries := map[string]string{}
	withFakeSyncKeychain(t, entries, nil, nil)

	key, err := syncSigningKey()
	if err != nil {
		t.Fatal(err)
	}
	if key == "" {
		t.Fatal("应自动生成非空密钥")
	}
	if entries[syncHMACSecretName] != key {
		t.Fatal("生成的密钥应被持久化到密钥库")
	}
}

func TestSyncSigningKeyGeneratesWhenKeychainMissing(t *testing.T) {
	t.Setenv(syncHMACEnv, "")
	entries := map[string]string{}
	// A new key should also be generated and persisted when the keychain read errors
	withFakeSyncKeychain(t, entries, errors.New("missing"), nil)

	key, err := syncSigningKey()
	if err != nil {
		t.Fatal(err)
	}
	if entries[syncHMACSecretName] != key {
		t.Fatal("读取失败时应生成并持久化新密钥")
	}
}

func TestSyncSigningKeyPersistError(t *testing.T) {
	t.Setenv(syncHMACEnv, "")
	withFakeSyncKeychain(t, map[string]string{}, errors.New("missing"), errors.New("save failed"))

	if _, err := syncSigningKey(); err == nil {
		t.Fatal("持久化失败应返回错误")
	}
}

func TestSyncSigningKeyRandError(t *testing.T) {
	t.Setenv(syncHMACEnv, "")
	withFakeSyncKeychain(t, map[string]string{}, errors.New("missing"), nil)
	withFailingRand(t)

	if _, err := syncSigningKey(); err == nil {
		t.Fatal("随机源失败应返回错误")
	}
}

// --- Encrypted envelope ---

func TestSealSyncPayloadEmptyKey(t *testing.T) {
	if _, err := sealSyncPayload([]byte("x"), ""); err == nil {
		t.Fatal("空密钥应拒绝加密")
	}
}

func TestSealSyncPayloadRandError(t *testing.T) {
	withFailingRand(t)
	if _, err := sealSyncPayload([]byte("x"), "key"); err == nil {
		t.Fatal("随机源失败应返回错误")
	}
}

func TestOpenSyncPayloadEmptyKey(t *testing.T) {
	if _, err := openSyncPayload([]byte("{}"), ""); err == nil {
		t.Fatal("空密钥应拒绝校验")
	}
}

func TestOpenSyncPayloadInvalidJSON(t *testing.T) {
	if _, err := openSyncPayload([]byte("not-json"), "k"); err == nil {
		t.Fatal("非法 JSON 应被拒绝")
	}
}

func TestOpenSyncPayloadUnsupportedVersion(t *testing.T) {
	raw, _ := json.Marshal(signedEnvelope{Version: "9"})
	if _, err := openSyncPayload(raw, "k"); err == nil {
		t.Fatal("未知信封版本应被拒绝")
	}
}

func TestOpenLegacySyncPayloadWrongAlgorithm(t *testing.T) {
	env := signedEnvelope{Version: syncEnvelopeLegacyVersion, Algorithm: "sha1", Payload: "eA==", Signature: "00"}
	raw, _ := json.Marshal(env)
	if _, err := openSyncPayload(raw, "k"); err == nil {
		t.Fatal("算法不符应被拒绝")
	}
}

func TestOpenLegacySyncPayloadBadBase64(t *testing.T) {
	env := signedEnvelope{Version: syncEnvelopeLegacyVersion, Algorithm: syncEnvelopeAlgorithm, Payload: "!!!", Signature: "00"}
	raw, _ := json.Marshal(env)
	if _, err := openSyncPayload(raw, "k"); err == nil {
		t.Fatal("payload 非法 base64 应被拒绝")
	}
}

func TestOpenLegacySyncPayloadBadSignature(t *testing.T) {
	payload := []byte("legacy-data")
	env := signedEnvelope{
		Version:   syncEnvelopeLegacyVersion,
		Algorithm: syncEnvelopeAlgorithm,
		Payload:   base64.StdEncoding.EncodeToString(payload),
		Signature: NewHMACSigner("other").Sign(payload),
	}
	raw, _ := json.Marshal(env)
	if _, err := openSyncPayload(raw, "k"); err == nil {
		t.Fatal("v1 签名不匹配应被拒绝")
	}
}

func TestOpenEncryptedSyncPayloadWrongAlgorithm(t *testing.T) {
	env := sealedEnv(t, "k")
	env.Algorithm = "md5"
	if _, err := openSyncPayload(signEnvelope(env, "k"), "k"); err == nil {
		t.Fatal("算法不符应被拒绝")
	}
}

func TestOpenEncryptedSyncPayloadWrongCipher(t *testing.T) {
	env := sealedEnv(t, "k")
	env.Cipher = "aes-128-cbc"
	if _, err := openSyncPayload(signEnvelope(env, "k"), "k"); err == nil {
		t.Fatal("cipher 不符应被拒绝")
	}
}

func TestOpenEncryptedSyncPayloadMissingIssuedAt(t *testing.T) {
	env := sealedEnv(t, "k")
	env.IssuedAt = 0
	if _, err := openSyncPayload(signEnvelope(env, "k"), "k"); err == nil {
		t.Fatal("缺少签发时间应被拒绝")
	}
}

func TestOpenEncryptedSyncPayloadFutureIssued(t *testing.T) {
	env := sealedEnv(t, "k")
	env.IssuedAt = time.Now().Add(10 * time.Minute).Unix()
	if _, err := openSyncPayload(signEnvelope(env, "k"), "k"); err == nil {
		t.Fatal("未来签发的信封应被拒绝")
	}
}

func TestOpenEncryptedSyncPayloadNonceBadBase64(t *testing.T) {
	env := sealedEnv(t, "k")
	env.Nonce = "!!!"
	if _, err := openSyncPayload(signEnvelope(env, "k"), "k"); err == nil {
		t.Fatal("nonce 非法 base64 应被拒绝")
	}
}

func TestOpenEncryptedSyncPayloadBadSignature(t *testing.T) {
	env := sealedEnv(t, "k")
	env.Signature = strings.Repeat("0", len(env.Signature))
	raw, _ := json.Marshal(env)
	if _, err := openSyncPayload(raw, "k"); err == nil {
		t.Fatal("签名错误应被拒绝")
	}
}

func TestOpenEncryptedSyncPayloadPayloadBadBase64(t *testing.T) {
	env := sealedEnv(t, "k")
	env.Payload = "!!!"
	if _, err := openSyncPayload(signEnvelope(env, "k"), "k"); err == nil {
		t.Fatal("payload 非法 base64 应被拒绝")
	}
}

func TestOpenEncryptedSyncPayloadNonceWrongLength(t *testing.T) {
	env := sealedEnv(t, "k")
	env.Nonce = base64.StdEncoding.EncodeToString([]byte("short"))
	if _, err := openSyncPayload(signEnvelope(env, "k"), "k"); err == nil {
		t.Fatal("nonce 长度非法应被拒绝")
	}
}

func TestOpenEncryptedSyncPayloadDecryptFail(t *testing.T) {
	env := sealedEnv(t, "k")
	ct, err := base64.StdEncoding.DecodeString(env.Payload)
	if err != nil {
		t.Fatal(err)
	}
	ct[0] ^= 0xff
	env.Payload = base64.StdEncoding.EncodeToString(ct)
	if _, err := openSyncPayload(signEnvelope(env, "k"), "k"); err == nil {
		t.Fatal("密文被篡改应被拒绝")
	}
}
