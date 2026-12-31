package clock

import (
	"testing"
	"time"
)

func TestRealClock_NowIsCurrent(t *testing.T) {
	before := time.Now()
	got := RealClock{}.Now()
	if got.Before(before) || time.Since(got) > time.Minute {
		t.Errorf("RealClock.Now() = %v", got)
	}
}
