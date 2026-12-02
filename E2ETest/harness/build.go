package harness

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

// 二进制编译缓存：同一进程内多次 Start/StartClient 复用同一次编译结果，
// 避免每个用例重复 go build（Wails 客户端尤其昂贵）。
// 缓存目录在进程结束时由 e2e 包的 TestMain 调用 CleanupBinCache 删除。
var (
	binCacheMu   sync.Mutex
	binCacheRoot string
)

// cachedBinary 返回 key 对应的二进制；首次调用时在缓存目录内构建。
func cachedBinary(t *testing.T, key, workDir string, buildArgs ...string) string {
	t.Helper()
	binCacheMu.Lock()
	defer binCacheMu.Unlock()

	if binCacheRoot == "" {
		root, err := os.MkdirTemp("", "seasagi-e2e-bin-")
		if err != nil {
			t.Fatalf("cachedBinary: 创建编译缓存目录: %v", err)
		}
		binCacheRoot = root
	}
	out := filepath.Join(binCacheRoot, key)
	if _, err := os.Stat(out); err == nil {
		return out
	}

	args := append([]string{"build", "-o", out}, buildArgs...)
	cmd := exec.Command("go", args...)
	cmd.Dir = workDir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cachedBinary: 编译 %s 失败: %v\n%s", key, err, output)
	}
	return out
}

// CleanupBinCache 删除本进程的二进制编译缓存；由 e2e 包 TestMain 在退出前调用。
func CleanupBinCache() {
	binCacheMu.Lock()
	defer binCacheMu.Unlock()
	if binCacheRoot != "" {
		_ = os.RemoveAll(binCacheRoot)
		binCacheRoot = ""
	}
}
