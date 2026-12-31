package overview

import (
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/machine"
)

// Thresholds of the Machine section.
const (
	lowMemoryPct   = 15 // warn below this share of available memory
	lowDiskPct     = 15
	fullDiskPct    = 5
	backupLateAge  = 26 * time.Hour
	backupStaleAge = 50 * time.Hour
)

// meter is a capacity with its usage bar; Known is false when it cannot be read.
type meter struct {
	Known       bool
	Free, Total uint64
	FreePct     int
	UsedPct     int
	Tone        string // ok, warn or bad
}

// newMeter rates free of total: warn below warnPct, bad below badPct.
func newMeter(free, total uint64, warnPct, badPct int) meter {
	if total == 0 {
		return meter{}
	}
	m := meter{Known: true, Free: free, Total: total, Tone: "ok"}
	ratio := float64(free) * 100 / float64(total)
	m.FreePct = int(ratio)
	m.UsedPct = 100 - m.FreePct
	switch {
	case ratio < float64(badPct):
		m.Tone = "bad"
	case ratio < float64(warnPct):
		m.Tone = "warn"
	}
	return m
}

type machineData struct {
	machine.Info
	Memory, Disk meter
	Status       widget.Pill // of the latest backup
}

func newMachineData(now time.Time, in machine.Info) machineData {
	return machineData{
		Info:   in,
		Memory: newMeter(in.MemAvailable, in.MemTotal, lowMemoryPct, 0),
		Disk:   newMeter(in.DiskFree, in.DiskTotal, lowDiskPct, fullDiskPct),
		Status: backupPill(now, in.Backup),
	}
}

func backupPill(now time.Time, b machine.Backup) widget.Pill {
	switch age := now.Sub(b.FinishedAt); {
	case !b.Configured:
		return widget.Pill{}
	case b.Error != "":
		return widget.Pill{Text: "unknown", Tone: "bad"}
	case age > backupStaleAge:
		return widget.Pill{Text: "stale", Tone: "bad"}
	case age > backupLateAge:
		return widget.Pill{Text: "late", Tone: "warn"}
	}
	return widget.Pill{Text: "fresh", Tone: "ok"}
}
