package ui

// Hàm định dạng để hiển thị (thời gian, số tiền, dung lượng...), không có I/O.

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/journey"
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

// HumanDuration formats a duration: below a minute as Go does, rounded ("640ms",
// "2.3s"); from a minute on as its two largest non-zero units ("1 h 30 min",
// "2 days 3 h"), the rest cut off.
func HumanDuration(d time.Duration) string {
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

// MsTime turns stored epoch millis into a time (zero for 0 = "never").
func MsTime(ms int64) time.Time {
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

// VNTime formats a time in Vietnam time, the zone of the Journeys page.
func VNTime(t time.Time, layout string) string {
	if t.IsZero() {
		return "-"
	}
	return t.In(journey.Zone).Format(layout)
}

// byteSize formats a size with binary units.
func byteSize(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	f, i := float64(n)/unit, 0
	for f >= unit && i < 3 {
		f /= unit
		i++
	}
	return fmt.Sprintf("%.1f %ciB", f, "KMGT"[i])
}

// VND writes whole VND grouped: -99.000đ.
func VND(n int64) string {
	sign, s := "", strconv.FormatInt(n, 10)
	if s[0] == '-' {
		sign, s = "-", s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return sign + s + "đ"
}

// MaskEmail keeps the first character and the domain: a***@example.com.
func MaskEmail(email string) string {
	at := strings.LastIndexByte(email, '@')
	if at <= 0 {
		return "***"
	}
	_, size := utf8.DecodeRuneInString(email)
	return email[:size] + "***" + email[at:]
}

// ShortID is enough of a UUID to tell rows apart.
func ShortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
