// Package traffic keeps in-memory statistics of the finished HTTP requests of
// the last 24 hours for the /admin Traffic page (docs/design.md §8b). Requests
// are grouped by the router's pattern, never by the raw path, so the number of
// groups is bounded by the number of routes. Nothing is persisted.
package traffic

// Đếm request 24 giờ gần nhất cho /admin/monitor/traffic, chỉ trong RAM. Gộp theo mẫu route ("GET /v1/pokemon/{id}")
// chứ không theo đường dẫn thật, để bot quét linh tinh không làm phình bộ nhớ.

import (
	"net/http"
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
