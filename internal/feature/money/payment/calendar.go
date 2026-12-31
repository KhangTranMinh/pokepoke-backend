package payment

import "time"

// Periods of a plan (api.md §19.3).
const (
	periodMonth = "month"
	periodYear  = "year"

	// Short periods of a test account, its grace and how often it renews
	// before it is canceled, like the license testers of a store.
	testMonth        = 3 * time.Minute
	testYear         = 10 * time.Minute
	testGrace        = time.Minute
	TestRenewalLimit = 6

	// Grace is how long after a declined renewal the plan goes on and when the
	// card is asked once more.
	Grace = 3 * 24 * time.Hour
)

// periodEdge is the start of the n-th period after anchor (n = 0 is anchor
// itself), so period n runs from periodEdge(n) to periodEdge(n+1). It is always
// counted from the anchor, never from the period before, so a short month does
// not move the day for good: 31/01, 28/02, 31/03 (docs/design.md §13.7). A day
// the month does not have becomes its last one; the time of day is kept; UTC.
// test gives the short periods of a test account.
func periodEdge(anchor time.Time, period string, n int, test bool) time.Time {
	anchor = anchor.UTC()
	if test {
		step := testMonth
		if period == periodYear {
			step = testYear
		}
		return anchor.Add(time.Duration(n) * step)
	}
	months := n
	if period == periodYear {
		months = 12 * n
	}
	y, m, d := anchor.Date()
	// Day 1 never overflows into the month after.
	first := time.Date(y, m+time.Month(months), 1, anchor.Hour(), anchor.Minute(), anchor.Second(), anchor.Nanosecond(), time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(d, last)-1)
}

func graceOf(test bool) time.Duration {
	if test {
		return testGrace
	}
	return Grace
}
