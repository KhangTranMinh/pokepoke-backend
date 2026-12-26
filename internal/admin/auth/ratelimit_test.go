package auth

import (
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/fakes"
)

func TestAttemptLimiter_SlidingWindow(t *testing.T) {
	clk := fakes.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	l := newAttemptLimiter(clk, 3, time.Minute)
	for i := 0; i < 3; i++ {
		if _, ok := l.allow("a"); !ok {
			t.Fatalf("attempt %d refused", i+1)
		}
		clk.Advance(10 * time.Second)
	}
	wait, ok := l.allow("a")
	if ok || wait != 30*time.Second {
		t.Fatalf("4th attempt: ok=%v wait=%v, want refused for 30s", ok, wait)
	}
	if _, ok := l.allow("b"); !ok {
		t.Fatal("other key refused")
	}
	clk.Advance(30 * time.Second) // the first attempt (t=0) leaves the window at t=60s
	if _, ok := l.allow("a"); !ok {
		t.Fatal("attempt after the oldest left the window refused")
	}
}
