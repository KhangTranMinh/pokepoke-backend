// Package widget is what the pages of /admin draw besides tables and forms:
// status pills, the bar chart and the old → new lines of a change.
package widget

// Nhãn màu trạng thái.

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

// Pill is a coloured status badge; Tone is ok, warn, bad, info or neutral.
type Pill struct{ Text, Tone string }

// JobPill is the badge of a value.
func JobPill(j jobstatus.Job) Pill {
	switch {
	case j.Running:
		return Pill{"running", "info"}
	case j.LastError != "":
		return Pill{"error", "bad"}
	case j.Runs > 0:
		return Pill{"idle", "ok"}
	}
	return Pill{"not run yet", "neutral"}
}

// PushPill is the badge of a value.
func PushPill(status string) Pill {
	switch status {
	case db.PushSent:
		return Pill{status, "ok"}
	case db.PushFailed:
		return Pill{status, "bad"}
	case db.PushPending:
		return Pill{status, "warn"}
	}
	return Pill{status, "neutral"}
}

// LevelPill is the badge of a value.
func LevelPill(level string) Pill {
	switch level {
	case "ERROR":
		return Pill{level, "bad"}
	case "WARN":
		return Pill{level, "warn"}
	case "INFO":
		return Pill{level, "info"}
	}
	return Pill{level, "neutral"}
}

// YesNoPill is the badge of a value.
func YesNoPill(b bool) Pill {
	if b {
		return Pill{"yes", "ok"}
	}
	return Pill{"no", "neutral"}
}
