package traffic

// Tổng hợp 24 giờ gần nhất cho trang Traffic.

import (
	"slices"
	"strings"
	"time"
)

// Route is the summary of one route (or of all of them).
type Route struct {
	Name           string
	Count, C4xx    int64
	C5xx, LastHour int64
	P50, P95       Latency
}

// Hour is one hour of the window.
type Hour struct {
	Start             time.Time
	Count, C4xx, C5xx int64
}

// Snapshot is a consistent copy of the statistics.
type Snapshot struct {
	Started time.Time
	Partial bool    // the recorder is younger than the window
	Hourly  []Hour  // Hours entries, oldest first
	Routes  []Route // most requests first
	Total   Route
}

// Snapshot summarises the last 24 hours.
func (r *Recorder) Snapshot() Snapshot {
	now := r.clk.Now()
	hour, minute := now.Unix()/3600, now.Unix()/60
	s := Snapshot{Started: r.started, Partial: now.Sub(r.started) < Hours*time.Hour}

	r.mu.Lock()
	defer r.mu.Unlock()
	routes := map[string]*counts{}
	total := &counts{}
	for h := hour - Hours + 1; h <= hour; h++ {
		out := Hour{Start: time.Unix(h*3600, 0).UTC()}
		if b := &r.hours[h%Hours]; b.hour == h {
			for name, c := range b.routes {
				if routes[name] == nil {
					routes[name] = &counts{}
				}
				routes[name].add(c)
				total.add(c)
				out.Count, out.C4xx, out.C5xx = out.Count+c.n, out.C4xx+c.c4, out.C5xx+c.c5
			}
		}
		s.Hourly = append(s.Hourly, out)
	}

	summary := func(name string, c *counts, lastHour int64) Route {
		return Route{Name: name, Count: c.n, C4xx: c.c4, C5xx: c.c5, LastHour: lastHour, P50: c.percentile(50), P95: c.percentile(95)}
	}
	var lastTotal int64
	for name, c := range routes {
		var last int64
		if m := r.minutes[name]; m != nil {
			for _, sl := range m {
				if sl.minute > minute-int64(len(m)) && sl.minute <= minute {
					last += sl.n
				}
			}
		}
		lastTotal += last
		s.Routes = append(s.Routes, summary(name, c, last))
	}
	slices.SortFunc(s.Routes, func(a, b Route) int {
		if a.Count != b.Count {
			return int(b.Count - a.Count)
		}
		return strings.Compare(a.Name, b.Name)
	})
	s.Total = summary("", total, lastTotal)
	return s
}
