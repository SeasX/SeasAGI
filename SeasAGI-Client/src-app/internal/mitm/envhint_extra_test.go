package mitm

import (
	"runtime"
	"testing"
)

// TestDetectShellTypeShAndEmpty covers detectShellType's sh branch and the empty SHELL fallback branch.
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

	// Drive the default (POSIX) branch via DetectShellEnv and confirm the sh output
	t.Setenv("SHELL", "/bin/sh")
	hint := DetectShellEnv("127.0.0.1:8080")
	if hint.Shell != "sh" {
		t.Errorf("DetectShellEnv 应为 sh，实际 %q", hint.Shell)
	}
	if hint.ExportCmds == "" || hint.UnsetCmds == "" {
		t.Error("sh 的导出/取消命令不应为空")
	}
}
