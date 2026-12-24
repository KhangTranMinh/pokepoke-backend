package clock

import (
	"testing"
	"time"
)

func TestSystem_NowIsCurrent(t *testing.T) {
	before := time.Now()
	got := System{}.Now()
	if got.Before(before) || time.Since(got) > time.Minute {
		t.Errorf("System.Now() = %v", got)
	}
}
