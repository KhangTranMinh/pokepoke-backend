package journey

import (
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
)

// Limits of the date filter.
const (
	MaxDays     = 30
	DefaultDays = 7
	dayLayout   = "2006-01-02"
)

// Values of Filter.Data.
const (
	DataAll  = ""
	DataReal = "real"
	DataDemo = "demo"
)

// Filter is what the three views share. Days are Vietnam days, both included.
type Filter struct {
	From, To string // "2006-01-02"
	Platform string // "", "android" or "ios"
	Data     string // DataAll, DataReal or DataDemo
	Clamped  bool   // the range asked for was too long or back to front
}

// NewFilter reads a filter from form values: missing or bad days give the last
// DefaultDays days, a range longer than MaxDays keeps its end.
func NewFilter(get func(string) string, now time.Time) Filter {
	today := day(now.In(clock.Vietnam))
	parse := func(name string, fallback time.Time) time.Time {
		t, err := time.ParseInLocation(dayLayout, get(name), clock.Vietnam)
		if err != nil || t.Year() < 2000 || t.Year() > 2999 {
			return fallback
		}
		return t
	}
	to := parse("to", today)
	from := parse("from", to.AddDate(0, 0, 1-DefaultDays))
	var f Filter
	if from.After(to) {
		from, f.Clamped = to, true
	}
	if first := to.AddDate(0, 0, 1-MaxDays); from.Before(first) {
		from, f.Clamped = first, true
	}
	f.From, f.To = from.Format(dayLayout), to.Format(dayLayout)
	if v := get("platform"); v == "android" || v == "ios" {
		f.Platform = v
	}
	if v := get("data"); v == DataReal || v == DataDemo {
		f.Data = v
	}
	return f
}

// day is the start of the day of t.
func day(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// Bounds is the filter's range as [since, until) in epoch millis.
func (f Filter) Bounds() (since, until int64) {
	from, _ := time.ParseInLocation(dayLayout, f.From, clock.Vietnam) // made by NewFilter
	to, _ := time.ParseInLocation(dayLayout, f.To, clock.Vietnam)
	return from.UnixMilli(), to.AddDate(0, 0, 1).UnixMilli()
}

// demoRange is the values of events.demo the filter lets through.
func (f Filter) demoRange() (lo, hi int64) {
	switch f.Data {
	case DataReal:
		return 0, 0
	case DataDemo:
		return 1, 1
	}
	return 0, 1
}
