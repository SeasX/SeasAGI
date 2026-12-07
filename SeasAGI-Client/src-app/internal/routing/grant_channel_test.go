package routing

import "testing"

// R2-2: the health of the grant:// virtual channel must follow the platform snapshot status rather than always being healthy.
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
