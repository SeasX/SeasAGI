// Package harness 提供 SeasAGI 客户端与社区服务端的 E2E 黑盒编排：
// 编译并拉起真实的 platform-api / relay-gateway / 客户端网关进程，
// 仅通过公开 HTTP 契约驱动与断言。
//
// 本包不 import 任何 SeasAGI 仓库代码——跨仓库进程内复用受 Go internal
// 包规则限制不可行，两端只能以真实进程 + HTTP 黑盒方式联测。
//
// 企业版（Token 市场、快照加密、SSRF 防护等）的 E2E 用例位于闭源的
// SeasAGI-Server-Enterprise 仓库，不随本开源包发布。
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

// Env 是一次 E2E 运行的环境矩阵：临时目录、端口、密钥与两个进程的环境变量。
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

// NewCommunityEnv 生成社区版隔离运行环境。
// 社区版没有 Token 市场、快照加密与 SSRF 回环开关；
// relay 的通道来自本地 HOME 下的 relay-channels.json（见 SeedCommunityRelayChannel），
// 而非平台快照下发——这正是社区版的控制面/数据面真实契约。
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
			// 策略缓存加速到 2s：用例可观察控制面→数据面的快照拉取行为。
			"POLICY_CACHE_SEC=2",
			"HEALTH_CHECK_INTERVAL_SEC=30",
			// 放宽限流，避免用例批量的转发请求被 60rpm 默认值挡住。
			"RATE_LIMIT_RPM=100000",
		},
	}
}

// SetRelayEnv 覆盖/追加 relay 进程的环境变量（用于按用例调整限流等参数）。
func (e *Env) SetRelayEnv(key, value string) {
	e.RelayEnv = setEnvKV(e.RelayEnv, key, value)
}

// SetPlatformEnv 覆盖/追加 platform 进程的环境变量。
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

// randomHex 返回 64 位十六进制随机密钥（32 字节熵）。
func randomHex() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("e2etest: rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// freePort 探测一个空闲 TCP 端口供子进程监听（探测后立即释放，存在极小竞态窗口）。
func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("freePort: %v", err)
	}
	defer l.Close()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}
