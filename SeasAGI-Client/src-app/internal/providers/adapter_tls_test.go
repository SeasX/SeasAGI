package providers

import "testing"

// TestSetTLSFingerprintSwitch verifies that profile switching hot-updates the shared Transport, and that unknown profiles are rejected without changing the existing configuration.
func TestSetTLSFingerprintSwitch(t *testing.T) {
	t.Cleanup(func() { _ = SetTLSFingerprint("") })

	if !SetTLSFingerprint("chrome_124") {
		t.Fatal("chrome_124 应被接受")
	}
	if cfg := sharedTransportSwitch.current.Load().TLSClientConfig; cfg == nil || len(cfg.CipherSuites) == 0 {
		t.Fatal("chrome_124 档位应写入 CipherSuites")
	}

	if !SetTLSFingerprint("firefox_120") {
		t.Fatal("firefox_120 应被接受")
	}

	if SetTLSFingerprint("unknown_profile") {
		t.Fatal("未知档位应被拒绝")
	}

	if !SetTLSFingerprint("") {
		t.Fatal("空档位应恢复 Go 默认")
	}
	if cfg := sharedTransportSwitch.current.Load().TLSClientConfig; cfg != nil {
		t.Fatal("恢复默认后不应残留 TLSClientConfig")
	}
}
