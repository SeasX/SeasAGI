package harness

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

// Binary build cache: repeated Start/StartClient calls within one process reuse a single build result,
// avoiding a go build per case (which is especially expensive for the Wails client).
// The cache directory is removed by the e2e package's TestMain via CleanupBinCache when the process exits.
var (
	binCacheMu   sync.Mutex
	binCacheRoot string
)

// cachedBinary returns the binary for key, building it into the cache directory on first use.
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

// CleanupBinCache removes this process's binary build cache; called by the e2e package's TestMain before exit.
func CleanupBinCache() {
	binCacheMu.Lock()
	defer binCacheMu.Unlock()
	if binCacheRoot != "" {
		_ = os.RemoveAll(binCacheRoot)
		binCacheRoot = ""
	}
}
