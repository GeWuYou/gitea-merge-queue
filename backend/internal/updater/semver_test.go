package updater

import "testing"

func TestSemVerParseAndCompare(t *testing.T) {
	cases := []struct {
		cur  string
		cand string
		want bool
	}{
		{"v0.1.0", "v0.2.0", true},
		{"0.1.0", "v0.1.1", true},
		{"v0.2.0", "v0.2.0", false},
		{"v0.2.0", "v0.1.9", false},
		{"v0.2.0-beta.1", "v0.2.0-beta.2", true},
		{"v0.2.0-beta.2", "v0.2.0-beta.10", true},
		{"v0.2.0-beta.2", "v0.2.0", true},
		{"v0.2.0", "v0.2.0-beta.9", false},
		{"dev", "v0.2.0", false},
		{"v0.1.0", "invalid", false},
	}
	for _, tc := range cases {
		if got := IsNewer(tc.cur, tc.cand); got != tc.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tc.cur, tc.cand, got, tc.want)
		}
	}
}
