package deeplink

import "testing"

// TestHandleParseError 覆盖 Handle 在 URL 解析失败时直接返回错误的路径。
func TestHandleParseError(t *testing.T) {
	m := NewManager()
	if err := m.Handle("https://example.com/import-provider"); err == nil {
		t.Fatal("expected error when parsing an unsupported scheme")
	}
}

// TestRegisterURLSchemeDispatch 覆盖 RegisterURLScheme 在所有平台分支上的分发。
// 通过临时替换 runtimeGOOS 触发各分支，其默认值即真实 runtime.GOOS，属行为不变的测试钩子。
func TestRegisterURLSchemeDispatch(t *testing.T) {
	orig := runtimeGOOS
	t.Cleanup(func() { runtimeGOOS = orig })

	for _, goos := range []string{"darwin", "linux", "windows"} {
		runtimeGOOS = goos
		if err := RegisterURLScheme(); err != nil {
			t.Fatalf("RegisterURLScheme on %s returned error: %v", goos, err)
		}
	}
}
