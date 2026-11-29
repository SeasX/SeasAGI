package routing

import "testing"

// R2-2：grant:// 虚拟通道的健康度必须跟随平台快照状态，而非恒为 healthy。
func TestMarketGrantHealthMapping(t *testing.T) {
	cases := []struct {
		status string
		want   string
	}{
		{"active", "healthy"},
		{"exhausted", "down"},
		{"expired", "down"},
		{"revoked", "down"},
		{"", "unknown"},
		{"weird", "unknown"},
	}
	for _, tc := range cases {
		if got := marketGrantHealth(tc.status); got != tc.want {
			t.Fatalf("marketGrantHealth(%q) = %q, want %q", tc.status, got, tc.want)
		}
	}
}
