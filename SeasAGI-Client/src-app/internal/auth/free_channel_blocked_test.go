package auth

import "testing"

// R2-D5: the pre-flight gate reads the cached catalog snapshot —
// locked, exhausted, ended and zero-remaining entries block; open and
// unknown providers do not.
func TestFreeChannelBlocked(t *testing.T) {
	s := &Service{}
	if s.FreeChannelBlocked("cerebras") {
		t.Fatal("no snapshot must not block")
	}
	s.cacheFreeChannelAccess([]map[string]interface{}{
		{"provider_id": "cerebras", "access_state": "exhausted", "quota_limit": float64(100), "quota_remaining": float64(0)},
		{"provider_id": "groq", "access_state": "open", "quota_limit": float64(100), "quota_remaining": float64(40)},
		{"provider_id": "locked-one", "locked": true, "access_state": "login_required"},
		{"provider_id": "silent-zero", "access_state": "open", "quota_limit": float64(10), "quota_remaining": float64(0)},
	})
	for _, p := range []string{"cerebras", "locked-one", "silent-zero"} {
		if !s.FreeChannelBlocked(p) {
			t.Fatalf("%s should be blocked", p)
		}
	}
	for _, p := range []string{"groq", "never-seen"} {
		if s.FreeChannelBlocked(p) {
			t.Fatalf("%s should not be blocked", p)
		}
	}
}
