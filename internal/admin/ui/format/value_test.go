package format

import "testing"

func TestVND(t *testing.T) {
	for n, want := range map[int64]string{0: "0đ", 5: "5đ", 999: "999đ", 1000: "1.000đ", -99000: "-99.000đ", 100000000: "100.000.000đ"} {
		if got := VND(n); got != want {
			t.Errorf("vnd(%d) = %q, want %q", n, got, want)
		}
	}
}
