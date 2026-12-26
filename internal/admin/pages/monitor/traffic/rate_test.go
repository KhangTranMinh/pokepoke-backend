package traffic

import (
	"testing"
)

func TestRatePct(t *testing.T) {
	for _, tc := range []struct {
		n, total int64
		want     string
		bad      bool
	}{{0, 0, "-", false}, {0, 10, "0.0%", false}, {1, 100, "1.0%", false}, {2, 100, "2.0%", true}, {1, 100000, "<0.1%", false}} {
		if got, bad := ratePct(tc.n, tc.total), badRate(tc.n, tc.total); got != tc.want || bad != tc.bad {
			t.Errorf("%d/%d = %q %v", tc.n, tc.total, got, bad)
		}
	}
}
