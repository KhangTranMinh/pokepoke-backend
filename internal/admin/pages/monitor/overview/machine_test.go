package overview

import (
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/machine"
)

func TestNewMeter_Thresholds(t *testing.T) {
	for _, tc := range []struct {
		free uint64
		tone string
	}{{100, "ok"}, {15, "ok"}, {14, "warn"}, {5, "warn"}, {4, "bad"}, {0, "bad"}} {
		if m := newMeter(tc.free, 100, lowDiskPct, fullDiskPct); m.Tone != tc.tone || !m.Known {
			t.Errorf("free %d: %+v", tc.free, m)
		}
	}
	if newMeter(0, 0, 15, 5).Known {
		t.Error("unknown total is known")
	}
}

func TestBackupPill_Thresholds(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		age  time.Duration
		tone string
	}{{time.Hour, "ok"}, {26 * time.Hour, "ok"}, {26*time.Hour + 1, "warn"}, {50 * time.Hour, "warn"}, {50*time.Hour + 1, "bad"}} {
		if p := backupPill(now, machine.Backup{Configured: true, FinishedAt: now.Add(-tc.age)}); p.Tone != tc.tone {
			t.Errorf("age %s: %+v", tc.age, p)
		}
	}
}
