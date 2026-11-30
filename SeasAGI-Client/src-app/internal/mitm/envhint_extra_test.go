package mitm

import (
	"runtime"
	"testing"
)

// TestDetectShellTypeShAndEmpty 覆盖 detectShellType 的 sh 分支与空 SHELL 回退分支。
func TestDetectShellTypeShAndEmpty(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("non-windows only")
	}
	t.Setenv("SHELL", "/bin/sh")
	if got := detectShellType(); got != "sh" {
		t.Errorf("SHELL=/bin/sh 应识别为 sh，实际 %q", got)
	}

	t.Setenv("SHELL", "")
	if got := detectShellType(); got != "bash" {
		t.Errorf("空 SHELL 应回退 bash，实际 %q", got)
	}

	// 通过 DetectShellEnv 驱动默认（POSIX）分支，确认 sh 输出
	t.Setenv("SHELL", "/bin/sh")
	hint := DetectShellEnv("127.0.0.1:8080")
	if hint.Shell != "sh" {
		t.Errorf("DetectShellEnv 应为 sh，实际 %q", hint.Shell)
	}
	if hint.ExportCmds == "" || hint.UnsetCmds == "" {
		t.Error("sh 的导出/取消命令不应为空")
	}
}
