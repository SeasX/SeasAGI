package keychain

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
)

const (
	serviceName      = "com.seasagi.desktop"
	accessTokenKey   = "local_access_token"
	platformTokenKey = "platform_access_token"
	tokenLength      = 32
)

func GetOrCreateAccessToken() (string, error) {
	token, err := getKey(accessTokenKey)
	if err == nil && token != "" {
		return token, nil
	}
	token = generateToken()
	if err := saveKey(accessTokenKey, token); err != nil {
		return "", err
	}
	return token, nil
}

// GetAccessToken reads the local gateway token; returns an empty string if absent (no auto-generation).
func GetAccessToken() (string, error) {
	return getKey(accessTokenKey)
}

func GetMaskedAccessToken() (string, error) {
	token, err := getKey(accessTokenKey)
	if err != nil {
		return "", err
	}
	if len(token) > 8 {
		return token[:4] + "••••" + token[len(token)-4:], nil
	}
	return token, nil
}

func ResetAccessToken() (string, error) {
	token := generateToken()
	if err := saveKey(accessTokenKey, token); err != nil {
		return "", err
	}
	return token, nil
}

func SavePlatformToken(token string) error {
	return saveKey(platformTokenKey, token)
}

func GetPlatformToken() (string, error) {
	return getKey(platformTokenKey)
}

func ClearPlatformToken() error {
	_ = deleteKey(platformTokenKey)
	return nil
}

func SaveChannelKey(channelID, apiKey string) error {
	return saveKey("channel_"+channelID, apiKey)
}

func GetChannelKey(channelID string) (string, error) {
	return getKey("channel_" + channelID)
}

func DeleteChannelKey(channelID string) error {
	return deleteKey("channel_" + channelID)
}

// SaveChannelKeys stores multiple keys in the keychain as a JSON array, avoiding plaintext in config.json.
func SaveChannelKeys(channelID string, apiKeys []string) error {
	if len(apiKeys) == 0 {
		return nil
	}
	data, err := json.Marshal(apiKeys)
	if err != nil {
		return err
	}
	return saveKey("channel_keys_"+channelID, string(data))
}

// GetChannelKeys reads multiple keys from the keychain. Returns an empty slice when not configured.
func GetChannelKeys(channelID string) ([]string, error) {
	raw, err := getKey("channel_keys_" + channelID)
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return nil, nil
	}
	var keys []string
	if err := json.Unmarshal([]byte(raw), &keys); err != nil {
		return nil, err
	}
	return keys, nil
}

// DeleteChannelKeys deletes the keychain entry for multiple keys.
func DeleteChannelKeys(channelID string) error {
	return deleteKey("channel_keys_" + channelID)
}

// SaveSecret saves an arbitrarily named secret (e.g. a node shared secret for the A-side, an OAuth refresh token).
func SaveSecret(name, value string) error {
	if name == "" {
		return fmt.Errorf("secret name is required")
	}
	return saveKey("secret_"+name, value)
}

// GetSecret reads an arbitrarily named secret; returns an empty string if absent.
// Read failures (e.g. corrupted storage, insufficient permissions, decryption failure) return an error instead of being silently swallowed.
func GetSecret(name string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("secret name is required")
	}
	return getKey("secret_" + name)
}

// DeleteSecret deletes a named secret.
func DeleteSecret(name string) error {
	return deleteKey("secret_" + name)
}

func generateToken() string {
	const charset = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	result := make([]byte, tokenLength)
	for i := range result {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(charset))))
		result[i] = charset[n.Int64()]
	}
	return string(result)
}

// envKeyName is only used for compatibility with legacy environment variable naming (diagnostics/migration hints) and is no longer used for credential storage.
func envKeyName(keyID string) string {
	replacer := strings.NewReplacer(".", "_", "-", "_")
	return "SEASAGI_" + strings.ToUpper(replacer.Replace(keyID))
}

// Platform implementations (see store_darwin.go / store_windows.go / store_file.go):
//   - macOS: system Keychain (Security.framework; secrets never pass through subprocess argv)
//   - Windows: encrypted with DPAPI, then persisted to a 0600 file
//   - Others (Linux, etc.): encrypted with AES-256-GCM, then persisted to a 0600 file; the master key is also 0600
//
// No platform may write credentials to process environment variables: environment variables are visible to child processes and are not persisted.
// platformGetFunc/platformSaveFunc/platformDeleteFunc default to the platform-specific
// implementation. Tests replace them with an in-memory fake so that unit tests never
// touch the real OS keychain; behavior in production is unchanged.
var (
	platformGetFunc    = platformGet
	platformSaveFunc   = platformSave
	platformDeleteFunc = platformDelete
)

// Throwaway tooling binaries default to the in-memory store:
// `go test` binaries and the wailsbindings generator are
// unsigned and rebuilt on every run, so the OS keychain cannot
// verify them against an item's ACL (macOS answers with a
// password prompt) — and they must never read or write the
// user's real secrets in the first place. Every consumer gets
// this automatically; the production app binary is named
// differently and keeps the platform store. Tests for the
// platform stores themselves call the store functions directly
// and are unaffected.
func init() {
	if runningInThrowawayBinary() {
		platformGetFunc = memoryGet
		platformSaveFunc = memorySave
		platformDeleteFunc = memoryDelete
	}
}

func getKey(keyID string) (string, error) { return platformGetFunc(keyID) }
func saveKey(keyID, secret string) error  { return platformSaveFunc(keyID, secret) }
func deleteKey(keyID string) error        { return platformDeleteFunc(keyID) }
