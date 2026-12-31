package httpx

// Giới hạn số request theo IP, tránh một client dò mật khẩu hoặc làm nghẽn server.
// Thuật toán token bucket: mỗi IP có một "xô" token, mỗi request lấy một token, xô đầy lại đều theo thời gian.
// Lưu trong RAM nên restart là đếm lại từ đầu; chấp nhận được vì chỉ có một process mỗi môi trường.

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
)

// Rate limit defaults (docs/design.md §7.7), per client IP per minute.
const (
	AuthPerMinute  = 10
	OtherPerMinute = 120
	// limiterIdle is how long an unused limiter is kept before being swept.
	limiterIdle = 10 * time.Minute
	sweepEvery  = 5 * time.Minute
)

// ClientIP returns the caller's IP. X-Forwarded-For is trusted only when
// trustProxy is set AND the TCP peer is loopback (Caddy on the same host);
// then its last entry is the address the proxy saw. Otherwise it is the peer.
func ClientIP(r *http.Request, trustProxy bool) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	// Mọi request đều tới từ Caddy (127.0.0.1), nên IP thật nằm trong header X-Forwarded-For do Caddy ghi.
	// Ai cũng gửi được header này, nên chỉ tin khi kết nối đến từ chính máy này.
	if trustProxy && net.ParseIP(host).IsLoopback() {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(ip) != nil {
				return ip
			}
		}
	}
	return host
}

type bucket struct {
	lim  *rate.Limiter
	seen time.Time
}

// RateLimiter limits requests per client IP: /v1/auth/* 10 per minute,
// everything else 120 per minute (health checks are exempt).
type RateLimiter struct {
	TrustProxy bool
	Clock      clock.Clock

	mu        sync.Mutex
	auth      map[string]*bucket
	other     map[string]*bucket
	lastSweep time.Time
}

// Middleware returns the limiting middleware; over the limit it answers
// 429 rate_limited with Retry-After.
func (l *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/health/") {
			next.ServeHTTP(w, r)
			return
		}
		perMinute, group := OtherPerMinute, false
		if strings.HasPrefix(r.URL.Path, "/v1/auth/") {
			perMinute, group = AuthPerMinute, true
		}
		if wait, ok := l.allow(ClientIP(r, l.TrustProxy), perMinute, group); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
			WriteError(w, r, http.StatusTooManyRequests, CodeRateLimited, "Too many requests")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Allow takes one request out of the budget of ip, for a handler with a tighter
// limit of its own (use a separate RateLimiter for it). false = wait first.
func (l *RateLimiter) Allow(ip string, perMinute int) (wait time.Duration, ok bool) {
	return l.allow(ip, perMinute, false)
}

func (l *RateLimiter) allow(ip string, perMinute int, auth bool) (wait time.Duration, ok bool) {
	now := l.Clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.auth == nil {
		l.auth, l.other = map[string]*bucket{}, map[string]*bucket{}
	}
	// Dọn IP lâu không gọi, nếu không map sẽ phình mãi. App mobile ít gặp vì process hay bị kill,
	// còn server chạy nhiều tuần nên mọi map trong RAM đều cần cách dọn.
	if now.Sub(l.lastSweep) >= sweepEvery {
		for _, m := range []map[string]*bucket{l.auth, l.other} {
			for k, b := range m {
				if now.Sub(b.seen) >= limiterIdle {
					delete(m, k)
				}
			}
		}
		l.lastSweep = now
	}
	m := l.other
	if auth {
		m = l.auth
	}
	b := m[ip]
	if b == nil {
		// Burst = the whole per-minute allowance; refill evenly over the minute.
		b = &bucket{lim: rate.NewLimiter(rate.Limit(float64(perMinute)/60), perMinute)}
		m[ip] = b
	}
	b.seen = now
	res := b.lim.ReserveN(now, 1)
	if !res.OK() {
		return time.Minute, false
	}
	if d := res.DelayFrom(now); d > 0 {
		res.CancelAt(now) // do not consume budget for a rejected request
		return d, false
	}
	return 0, true
}
