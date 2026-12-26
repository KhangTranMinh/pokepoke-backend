package push

import (
	"testing"
)

func TestSuccessRate(t *testing.T) {
	for got, want := range map[string]string{successRate(0, 0): "-", successRate(1, 0): "100%", successRate(999, 1): "99%", successRate(0, 2): "0%"} {
		if got != want {
			t.Errorf("rate = %q, want %q", got, want)
		}
	}
}
