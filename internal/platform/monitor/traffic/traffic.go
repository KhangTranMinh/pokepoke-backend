// Package traffic keeps in-memory statistics of the finished HTTP requests of
// the last 24 hours for the /admin Traffic page (docs/design.md §8b). Requests
// are grouped by the router's pattern, never by the raw path, so the number of
// groups is bounded by the number of routes. Nothing is persisted.
package traffic

// Đếm request 24 giờ gần nhất cho /admin/traffic, chỉ trong RAM. Gộp theo mẫu route ("GET /v1/pokemon/{id}")
// chứ không theo đường dẫn thật, để bot quét linh tinh không làm phình bộ nhớ.

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
)

const (
	// Hours is the window: the current UTC hour and the 23 before it.
	Hours = 24
	// Unmatched groups requests that no route handled.
	Unmatched = "(unmatched)"

	adminPath = "/admin"
)

// bounds are the upper bounds (ms) of the latency histogram; one more bucket
// holds everything slower.
var bounds = [...]int{5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000}

// Latency is a percentile estimate: the upper bound of the histogram bucket it
// falls in.
type Latency struct {
	Millis int
	Over   bool // slower than the largest bound (Millis)
	Valid  bool // false = no request
}

func (l Latency) String() string {
	switch {
	case !l.Valid:
		return "-"
	case l.Over:
		return fmt.Sprintf("> %d ms", l.Millis)
	}
	return fmt.Sprintf("≤ %d ms", l.Millis)
}

type counts struct {
	n, c4, c5 int64
	hist      [len(bounds) + 1]int64
}

func (c *counts) add(o *counts) {
	c.n += o.n
	c.c4 += o.c4
	c.c5 += o.c5
	for i := range c.hist {
		c.hist[i] += o.hist[i]
	}
}

// percentile returns the bucket holding the p-th percentile (nearest rank).
func (c *counts) percentile(p int64) Latency {
	if c.n == 0 {
		return Latency{}
	}
	rank := (c.n*p + 99) / 100
	var seen int64
	for i, b := range bounds {
		if seen += c.hist[i]; seen >= rank {
			return Latency{Millis: b, Valid: true}
		}
	}
	return Latency{Millis: bounds[len(bounds)-1], Over: true, Valid: true}
}

// Mảng vòng: ô = giờ % 24. Ô mang số giờ khác nghĩa là dữ liệu của ngày trước, ghi đè khi dùng lại.
type hourBucket struct {
	hour   int64 // Unix time / 3600
	routes map[string]*counts
}

// minuteRing counts one route's requests per minute, for "last 60 minutes".
type minuteRing [60]struct{ minute, n int64 }

// Recorder is safe for concurrent use.
type Recorder struct {
	clk     clock.Clock
	started time.Time

	mu      sync.Mutex
	hours   [Hours]hourBucket
	minutes map[string]*minuteRing
}

// NewRecorder returns an empty recorder.
func NewRecorder(clk clock.Clock) *Recorder {
	return &Recorder{clk: clk, started: clk.Now(), minutes: map[string]*minuteRing{}}
}

// Record adds one finished request.
func (r *Recorder) Record(route string, status int, took time.Duration) {
	now := r.clk.Now()
	hour, minute := now.Unix()/3600, now.Unix()/60
	slot := 0
	for slot < len(bounds) && took > time.Duration(bounds[slot])*time.Millisecond {
		slot++
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	b := &r.hours[hour%Hours]
	if b.hour != hour || b.routes == nil {
		b.hour, b.routes = hour, map[string]*counts{}
	}
	c := b.routes[route]
	if c == nil {
		c = &counts{}
		b.routes[route] = c
	}
	c.n++
	switch {
	case status >= http.StatusInternalServerError:
		c.c5++
	case status >= http.StatusBadRequest:
		c.c4++
	}
	c.hist[slot]++

	m := r.minutes[route]
	if m == nil {
		m = &minuteRing{}
		r.minutes[route] = m
	}
	s := &m[minute%int64(len(m))]
	if s.minute != minute {
		s.minute, s.n = minute, 0
	}
	s.n++
}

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

// Middleware records every request except the dashboard's own. It must sit
// close to the router: the pattern is read from the request it passes on, so no
// middleware between the two may replace the request.
func (r *Recorder) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if p := req.URL.Path; p == adminPath || strings.HasPrefix(p, adminPath+"/") {
			next.ServeHTTP(w, req)
			return
		}
		start := r.clk.Now()
		sw := &statusWriter{ResponseWriter: w}
		returned := false
		defer func() {
			status := sw.status
			if status == 0 {
				status = http.StatusOK
				if !returned { // panic: the recover middleware answers 500
					status = http.StatusInternalServerError
				}
			}
			r.Record(routeOf(req), status, r.clk.Now().Sub(start))
		}()
		next.ServeHTTP(sw, req)
		returned = true
	})
}

// routeOf is the pattern the router matched; its catch-all "/" means none.
func routeOf(r *http.Request) string {
	if r.Pattern == "" || r.Pattern == "/" {
		return Unmatched
	}
	return r.Pattern
}

type statusWriter struct {
	http.ResponseWriter
	status int // 0 = nothing written
}

func (s *statusWriter) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(p []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }
