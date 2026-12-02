// Package e2e 承载 SeasAGI 的端到端黑盒用例：编译并拉起真实进程，仅通过公开 HTTP 契约驱动与断言。
package e2e

import (
	"os"
	"testing"

	"seasagi/e2etest/harness"
)

// TestMain 在所有用例结束后清理进程内二进制编译缓存，避免 /tmp 残留。
func TestMain(m *testing.M) {
	code := m.Run()
	harness.CleanupBinCache()
	os.Exit(code)
}
