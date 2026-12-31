package text

import (
	"testing"
	"time"
)

func TestVND(t *testing.T) {
	for n, want := range map[int64]string{0: "0đ", 5: "5đ", 999: "999đ", 1000: "1.000đ", -99000: "-99.000đ", 100000000: "100.000.000đ"} {
		if got := VND(n); got != want {
			t.Errorf("VND(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestISOTime(t *testing.T) {
	at := time.Date(2026, 12, 31, 7, 0, 5, 999_000_000, time.FixedZone("UTC+7", 7*60*60))
	const want = "2026-12-31T00:00:05Z"
	if got := ISOTime(at); got != want {
		t.Errorf("ISOTime = %q, want %q", got, want)
	}
	if got := ISOMillis(at.UnixMilli()); got != want {
		t.Errorf("ISOMillis = %q, want %q", got, want)
	}
}
