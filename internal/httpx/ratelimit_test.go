package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func limited(clk *testClock, trust bool) http.Handler {
	l := &RateLimiter{TrustProxy: trust, Clock: clk}
	return Chain(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }), RequestID, l.Middleware)
}

func hit(h http.Handler, path, remote, xff string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.RemoteAddr = remote
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRateLimit_AuthTenPerMinuteThen429WithRetryAfterThenRecovers(t *testing.T) {
	clk := &testClock{t: time.Unix(1_700_000_000, 0)}
	h := limited(clk, false)
	for i := 0; i < AuthPerMinute; i++ {
		if rec := hit(h, "/v1/auth/google", "1.2.3.4:5000", ""); rec.Code != http.StatusNoContent {
			t.Fatalf("request %d: %d", i, rec.Code)
		}
	}
	rec := hit(h, "/v1/auth/google", "1.2.3.4:5000", "")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), "rate_limited") {
		t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	// Another IP and another group are unaffected.
	if hit(h, "/v1/auth/google", "9.9.9.9:1", "").Code != http.StatusNoContent || hit(h, "/v1/pokemon", "1.2.3.4:5000", "").Code != http.StatusNoContent {
		t.Fatal("limits must be per IP and per group")
	}
	clk.add(7 * time.Second) // 10/min = one token per 6 s
	if hit(h, "/v1/auth/google", "1.2.3.4:5000", "").Code != http.StatusNoContent {
		t.Fatal("budget must refill")
	}
}

func TestRateLimit_OtherAllows120AndHealthIsExempt(t *testing.T) {
	clk := &testClock{t: time.Unix(1_700_000_000, 0)}
	h := limited(clk, false)
	for i := 0; i < OtherPerMinute; i++ {
		if hit(h, "/v1/pokemon", "1.1.1.1:1", "").Code != http.StatusNoContent {
			t.Fatalf("request %d limited", i)
		}
	}
	if hit(h, "/v1/pokemon", "1.1.1.1:1", "").Code != http.StatusTooManyRequests {
		t.Fatal("121st must be limited")
	}
	for i := 0; i < 500; i++ {
		if hit(h, "/health/live", "1.1.1.1:1", "").Code != http.StatusNoContent {
			t.Fatal("health must not be limited")
		}
	}
}

func TestClientIP_TrustsForwardedForOnlyFromLoopbackWhenEnabled(t *testing.T) {
	for _, tc := range []struct {
		name   string
		trust  bool
		remote string
		xff    string
		want   string
	}{
		{"trusted proxy, loopback", true, "127.0.0.1:4000", "203.0.113.7", "203.0.113.7"},
		{"last entry wins", true, "127.0.0.1:4000", "6.6.6.6, 203.0.113.7", "203.0.113.7"},
		{"ipv6 loopback", true, "[::1]:4000", "203.0.113.7", "203.0.113.7"},
		{"not loopback: spoof ignored", true, "198.51.100.9:4000", "203.0.113.7", "198.51.100.9"},
		{"trust disabled", false, "127.0.0.1:4000", "203.0.113.7", "127.0.0.1"},
		{"garbage header", true, "127.0.0.1:4000", "not-an-ip", "127.0.0.1"},
		{"no header", true, "127.0.0.1:4000", "", "127.0.0.1"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = tc.remote
		if tc.xff != "" {
			r.Header.Set("X-Forwarded-For", tc.xff)
		}
		if got := ClientIP(r, tc.trust); got != tc.want {
			t.Errorf("%s: %q want %q", tc.name, got, tc.want)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "weird"
	if ClientIP(r, true) != "weird" {
		t.Error("unparseable RemoteAddr is returned as is")
	}
}

func TestRateLimit_SweepsIdleBuckets(t *testing.T) {
	clk := &testClock{t: time.Unix(1_700_000_000, 0)}
	l := &RateLimiter{Clock: clk}
	l.allow("1.1.1.1", 10, true)
	clk.add(limiterIdle + sweepEvery)
	l.allow("2.2.2.2", 10, true)
	if len(l.auth) != 1 {
		t.Fatalf("idle bucket not swept: %d", len(l.auth))
	}
}
