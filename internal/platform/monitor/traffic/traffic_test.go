package traffic

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newClock() *fakeClock { return &fakeClock{t: time.Date(2026, 12, 22, 10, 59, 0, 0, time.UTC)} }

func TestRecorder_BucketsByUTCHourAndExpiresAfter24Hours(t *testing.T) {
	clk := newClock()
	r := NewRecorder(clk)
	r.Record("GET /a", 200, time.Millisecond)
	clk.Advance(2 * time.Minute) // 11:01, the next hour
	r.Record("GET /a", 404, time.Millisecond)
	r.Record("GET /a", 503, time.Millisecond)

	s := r.Snapshot()
	if len(s.Hourly) != Hours {
		t.Fatalf("%d hours", len(s.Hourly))
	}
	prev, cur := s.Hourly[22], s.Hourly[23]
	if prev.Count != 1 || prev.Start.Hour() != 10 || cur.Count != 2 || cur.C4xx != 1 || cur.C5xx != 1 || cur.Start.Minute() != 0 {
		t.Fatalf("hours: %+v %+v", prev, cur)
	}
	if !s.Partial || s.Total.Count != 3 || s.Total.LastHour != 3 {
		t.Fatalf("total: %+v partial %v", s.Total, s.Partial)
	}

	clk.Advance(23 * time.Hour) // 10:01 next day: the 10:00 hour has left the window
	s = r.Snapshot()
	if !s.Partial || s.Total.Count != 2 || s.Total.LastHour != 0 {
		t.Fatalf("after 23h: %+v partial %v", s.Total, s.Partial)
	}
	clk.Advance(time.Hour)
	if s = r.Snapshot(); s.Partial || s.Total.Count != 0 || len(s.Routes) != 0 {
		t.Fatalf("after 24h: %+v", s.Total)
	}
	r.Record("GET /a", 200, 0) // reuses an old slot of the ring
	if s = r.Snapshot(); s.Total.Count != 1 || s.Total.LastHour != 1 {
		t.Fatalf("reused slot: %+v", s.Total)
	}
}

func TestRecorder_LastHourIsTheLast60Minutes(t *testing.T) {
	clk := newClock()
	r := NewRecorder(clk)
	r.Record("GET /a", 200, 0)
	clk.Advance(59 * time.Minute)
	if n := r.Snapshot().Total.LastHour; n != 1 {
		t.Fatalf("after 59 min: %d", n)
	}
	clk.Advance(time.Minute)
	if n := r.Snapshot().Total.LastHour; n != 0 {
		t.Fatalf("after 60 min: %d", n)
	}
}

func TestRecorder_PercentilesAreBucketUpperBounds(t *testing.T) {
	cases := []struct {
		name     string
		took     []time.Duration
		p50, p95 string
	}{
		{"none", nil, "-", "-"},
		{"on a bound stays in it", []time.Duration{50 * time.Millisecond}, "≤ 50 ms", "≤ 50 ms"},
		{"just over a bound", []time.Duration{50*time.Millisecond + 1}, "≤ 100 ms", "≤ 100 ms"},
		{"beyond the last bound", []time.Duration{9 * time.Second}, "> 5000 ms", "> 5000 ms"},
		{"slow tail", append(times(18, 3*time.Millisecond), times(2, 400*time.Millisecond)...), "≤ 5 ms", "≤ 500 ms"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRecorder(newClock())
			for _, d := range tc.took {
				r.Record("GET /a", 200, d)
			}
			total := r.Snapshot().Total
			if total.P50.String() != tc.p50 || total.P95.String() != tc.p95 {
				t.Errorf("p50 %s p95 %s, want %s %s", total.P50, total.P95, tc.p50, tc.p95)
			}
		})
	}
}

func times(n int, d time.Duration) []time.Duration {
	out := make([]time.Duration, n)
	for i := range out {
		out[i] = d
	}
	return out
}

func TestMiddleware_GroupsByPatternAndSkipsTheDashboard(t *testing.T) {
	clk := newClock()
	r := NewRecorder(clk)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/pokemon/{id}", func(w http.ResponseWriter, _ *http.Request) {
		clk.Advance(30 * time.Millisecond)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /empty", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /fail", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	mux.HandleFunc("GET /panic", func(http.ResponseWriter, *http.Request) { panic("boom") })
	mux.HandleFunc("GET /admin", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	h := r.Middleware(mux)

	for _, p := range []string{"/v1/pokemon/1", "/v1/pokemon/25", "/empty", "/fail", "/nope/1", "/nope/2", "/admin", "/admin/monitor/logs"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, p, nil))
	}
	func() {
		defer func() { _ = recover() }()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/panic", nil))
	}()

	got := map[string]Route{}
	for _, rt := range r.Snapshot().Routes {
		got[rt.Name] = rt
	}
	if len(got) != 5 {
		t.Fatalf("routes: %+v", got)
	}
	if p := got["GET /v1/pokemon/{id}"]; p.Count != 2 || p.P95.String() != "≤ 50 ms" {
		t.Errorf("pokemon: %+v", p)
	}
	if u := got[Unmatched]; u.Count != 2 || u.C4xx != 2 {
		t.Errorf("unmatched: %+v", u)
	}
	if got["GET /fail"].C5xx != 1 || got["GET /panic"].C5xx != 1 || got["GET /empty"].C5xx != 0 {
		t.Errorf("statuses: %+v", got)
	}
	if routes := r.Snapshot().Routes; routes[0].Count < routes[len(routes)-1].Count {
		t.Error("not sorted by count")
	}
}

func TestRecorder_IsSafeForConcurrentUse(t *testing.T) {
	r := NewRecorder(newClock())
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 200 {
				r.Record("GET /a", 200, time.Millisecond)
				r.Snapshot()
			}
		})
	}
	wg.Wait()
	if n := r.Snapshot().Total.Count; n != 1600 {
		t.Fatalf("count = %d", n)
	}
}
