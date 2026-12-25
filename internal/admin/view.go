package admin

// Hàm định dạng để hiển thị (thời gian tương đối, nhãn màu...), không có I/O.

import (
	"fmt"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/jobstatus"
)

// ---- times ----

// ago describes t relative to now ("3 min ago", "in 12 min"); "-" for a zero t.
func ago(now, t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := now.Sub(t)
	future := d < 0
	if future {
		d = -d
	}
	var s string
	switch {
	case d < 5*time.Second:
		return "just now"
	case d < time.Minute:
		s = fmt.Sprintf("%d s", d/time.Second)
	case d < time.Hour:
		s = fmt.Sprintf("%d min", d/time.Minute)
	case d < 48*time.Hour:
		s = fmt.Sprintf("%d h", d/time.Hour)
	default:
		s = fmt.Sprintf("%d days", d/(24*time.Hour))
	}
	if future {
		return "in " + s
	}
	return s + " ago"
}

func absTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format("2006-01-02 15:04:05") + " UTC"
}

// humanDuration formats a duration: below a minute as Go does, rounded ("640ms",
// "2.3s"); from a minute on as its two largest non-zero units ("1 h 30 min",
// "2 days 3 h"), the rest cut off.
func humanDuration(d time.Duration) string {
	switch {
	case d < time.Second:
		d = d.Round(time.Millisecond)
	case d < time.Minute:
		d = d.Round(100 * time.Millisecond)
	}
	if d < time.Minute { // rounding may have reached a full second or minute
		return d.String()
	}
	day := 24 * time.Hour
	var parts []string
	if n := d / day; n == 1 {
		parts = append(parts, "1 day")
	} else if n > 1 {
		parts = append(parts, fmt.Sprintf("%d days", n))
	}
	for _, u := range []struct {
		n    time.Duration
		name string
	}{{d % day / time.Hour, "h"}, {d % time.Hour / time.Minute, "min"}, {d % time.Minute / time.Second, "s"}} {
		if u.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", u.n, u.name))
		}
	}
	return strings.Join(parts[:min(len(parts), 2)], " ")
}

// moment is what the "when" template shows: a relative time plus the absolute one.
type moment struct {
	Zero          bool
	Rel, Abs, ISO string
}

func newMoment(now, t time.Time) moment {
	if t.IsZero() {
		return moment{Zero: true}
	}
	return moment{Rel: ago(now, t), Abs: absTime(t), ISO: t.UTC().Format(time.RFC3339)}
}

// msTime turns stored epoch millis into a time (zero for 0 = "never").
func msTime(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// nextMoment is newMoment for a scheduled time: one already past is "due now".
func nextMoment(now, t time.Time) moment {
	m := newMoment(now, t)
	if !m.Zero && !t.After(now) {
		m.Rel = "due now"
	}
	return m
}

// vnTime formats a time in Vietnam time, the zone of the Journeys page.
func vnTime(t time.Time, layout string) string {
	if t.IsZero() {
		return "-"
	}
	return t.In(journey.Zone).Format(layout)
}

// ---- status pills ----

// pill is a coloured status badge; Tone is ok, warn, bad, info or neutral.
type pill struct{ Text, Tone string }

func jobPill(j jobstatus.Job) pill {
	switch {
	case j.Running:
		return pill{"running", "info"}
	case j.LastError != "":
		return pill{"error", "bad"}
	case j.Runs > 0:
		return pill{"idle", "ok"}
	}
	return pill{"not run yet", "neutral"}
}

func pushPill(status string) pill {
	switch status {
	case db.PushSent:
		return pill{status, "ok"}
	case db.PushFailed:
		return pill{status, "bad"}
	case db.PushPending:
		return pill{status, "warn"}
	}
	return pill{status, "neutral"}
}

func levelPill(level string) pill {
	switch level {
	case "ERROR":
		return pill{level, "bad"}
	case "WARN":
		return pill{level, "warn"}
	case "INFO":
		return pill{level, "info"}
	}
	return pill{level, "neutral"}
}

func yesNoPill(b bool) pill {
	if b {
		return pill{"yes", "ok"}
	}
	return pill{"no", "neutral"}
}

// ---- derived numbers ----

// share is one bar of the platform split (30-day active installations).
type share struct {
	Platform string
	N        int64
	Pct      int
}

type activeTotals struct{ Day, Week, Month int64 }

// summarise derives the device totals and the platform split from the breakdown
// (rows come ordered by platform).
func summarise(rows []db.BreakdownRow) (t activeTotals, shares []share) {
	for _, r := range rows {
		t.Day += r.Active1d
		t.Week += r.Active7d
		t.Month += r.Active30d
		if n := len(shares); n == 0 || shares[n-1].Platform != r.Platform {
			shares = append(shares, share{Platform: r.Platform})
		}
		shares[len(shares)-1].N += r.Active30d
	}
	for i := range shares {
		if t.Month > 0 {
			shares[i].Pct = int((shares[i].N*100 + t.Month/2) / t.Month)
		}
	}
	return t, shares
}

// successRate is sent / (sent + failed), rounded down so that any failure shows
// below 100%; "-" when nothing finished.
func successRate(sent, failed int64) string {
	if sent+failed == 0 {
		return "-"
	}
	return fmt.Sprintf("%d%%", sent*100/(sent+failed))
}
