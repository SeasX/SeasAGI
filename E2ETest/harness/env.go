// Package harness provides black-box E2E orchestration for the SeasAGI client and community server:
// build and launch the real platform-api / relay-gateway / client gateway processes,
// then drive and assert only through public HTTP contracts.
//
// This package imports no SeasAGI repository code — cross-repository in-process reuse is impossible
// under Go's internal package rules, so both sides can only be tested as real processes over HTTP.
//
// E2E cases for the enterprise edition (token marketplace, snapshot encryption, SSRF protection, etc.) live in the closed-source
// SeasAGI-Server-Enterprise repository and are not published with this open-source package.
package harness

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Env is the environment matrix for one E2E run: temp directory, ports, secrets, and the env vars of both processes.
type Env struct {
	Root          string
	ServerDir     string
	DBPath        string
	PlatformURL   string
	RelayURL      string
	AdminSecret   string
	InternalToken string
	PlatformEnv   []string
	RelayEnv      []string
}

// NewCommunityEnv builds an isolated community-edition run environment.
// The community edition has no token marketplace, snapshot encryption, or SSRF loopback switch;
// the relay's channels come from relay-channels.json under the local HOME (see SeedCommunityRelayChannel),
// not from a platform snapshot — that is exactly the community edition's real control-plane/data-plane contract.
func NewCommunityEnv(t *testing.T) *Env {
	t.Helper()
	root := t.TempDir()
	pp, rp := freePort(t), freePort(t)

	jwt, refresh, admin, internal, dataKey :=
		randomHex(), randomHex(), randomHex(), randomHex(), randomHex()

	platformURL := "http://127.0.0.1:" + pp
	dbPath := filepath.Join(root, "platform.db")
	return &Env{
		Root:          root,
		ServerDir:     communityServerDir(t),
		DBPath:        dbPath,
		PlatformURL:   platformURL,
		RelayURL:      "http://127.0.0.1:" + rp,
		AdminSecret:   admin,
		InternalToken: internal,
		PlatformEnv: []string{
			"GIN_MODE=debug",
			"DB_PATH=" + dbPath,
			"API_PORT=" + pp,
			"JWT_SECRET=" + jwt,
			"JWT_REFRESH_SECRET=" + refresh,
			"ADMIN_SECRET=" + admin,
			"SEASAGI_DATA_KEY=" + dataKey,
			"INTERNAL_API_TOKEN=" + internal,
		},
		RelayEnv: []string{
			"GIN_MODE=debug",
			"RELAY_PORT=" + rp,
			"JWT_SECRET=" + jwt,
			"ADMIN_SECRET=" + admin,
			"INTERNAL_API_TOKEN=" + internal,
			"PLATFORM_API_URL=" + platformURL,
			// Speed the policy cache up to 2s so cases can observe control-plane → data-plane snapshot pulls.
			"POLICY_CACHE_SEC=2",
			"HEALTH_CHECK_INTERVAL_SEC=30",
			// Relax rate limiting so batches of forwarded requests in cases are not blocked by the default 60rpm.
			"RATE_LIMIT_RPM=100000",
		},
	}
}

// SetRelayEnv overrides/appends the relay process env vars (e.g. to tune rate limiting per case).
func (e *Env) SetRelayEnv(key, value string) {
	e.RelayEnv = setEnvKV(e.RelayEnv, key, value)
}

// SetPlatformEnv overrides/appends the platform process env vars.
func (e *Env) SetPlatformEnv(key, value string) {
	e.PlatformEnv = setEnvKV(e.PlatformEnv, key, value)
}

func setEnvKV(env []string, key, value string) []string {
	prefix := key + "="
	for i, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			env[i] = prefix + value
			return env
		}
	}
	return append(env, prefix+value)
}

// randomHex returns a 64-character hex random secret (32 bytes of entropy).
func randomHex() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("e2etest: rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// freePort finds a free TCP port for a child process to listen on (released right after probing; a tiny race window remains).
func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("freePort: %v", err)
	}
	defer l.Close()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}
