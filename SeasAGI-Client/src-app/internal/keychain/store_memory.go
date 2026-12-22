package keychain

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// In-memory store used instead of the OS keychain when the
// process is a throwaway tooling binary (see the init in
// keychain.go). Test
// binaries are unsigned and rebuilt on every run, so macOS
// cannot verify them against a keychain item's ACL and prompts
// for the login keychain password — and the tests would be
// reading and writing the user's real secrets. The memory store
// keeps the same semantics (per-process persistence) with no OS
// involvement.

var memoryStore = struct {
	sync.Mutex
	values map[string]string
}{values: map[string]string{}}

func memoryGet(keyID string) (string, error) {
	memoryStore.Lock()
	defer memoryStore.Unlock()
	return memoryStore.values[keyID], nil
}

func memorySave(keyID, secret string) error {
	memoryStore.Lock()
	defer memoryStore.Unlock()
	memoryStore.values[keyID] = secret
	return nil
}

func memoryDelete(keyID string) error {
	memoryStore.Lock()
	defer memoryStore.Unlock()
	delete(memoryStore.values, keyID)
	return nil
}

// runningInThrowawayBinary reports whether this process is a
// throwaway tooling binary that must never touch the real OS
// keychain: a `go test` binary (<package>.test, or .test.exe on
// Windows), or the wailsbindings generator that `wails build`
// executes to enumerate the app's bound methods — it constructs
// the app (whose services read the platform token at startup)
// but is not the app, and must not see real credentials.
func runningInThrowawayBinary() bool {
	if len(os.Args) == 0 {
		return false
	}
	base := filepath.Base(os.Args[0])
	if base == "wailsbindings" || base == "wailsbindings.exe" {
		return true
	}
	return strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe")
}
