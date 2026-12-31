package auth

// Chống dò mật khẩu /admin: tối đa 5 lần đăng nhập mỗi phút mỗi IP, chặt hơn rate limit chung ở httpx.

import (
	"sync"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
)

// attemptLimiter allows at most limit attempts per IP in any sliding window.
// Every attempt counts, successful or not (design.md §8b: 5 / minute / IP).
type attemptLimiter struct {
	clk    clock.Clock
	limit  int
	window time.Duration

	mu   sync.Mutex
	hits map[string][]time.Time
}

func newAttemptLimiter(clk clock.Clock, limit int, window time.Duration) *attemptLimiter {
	return &attemptLimiter{clk: clk, limit: limit, window: window, hits: map[string][]time.Time{}}
}

// allow records an attempt of ip. When over the limit it records nothing and
// returns how long until the oldest attempt leaves the window.
func (l *attemptLimiter) allow(ip string) (wait time.Duration, ok bool) {
	now := l.clk.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, v := range l.hits { // sweep idle IPs
		if len(v) == 0 || now.Sub(v[len(v)-1]) >= l.window {
			delete(l.hits, k)
		}
	}
	cur := l.hits[ip]
	i := 0
	for i < len(cur) && now.Sub(cur[i]) >= l.window {
		i++
	}
	cur = cur[i:]
	if len(cur) >= l.limit {
		l.hits[ip] = cur
		return l.window - now.Sub(cur[0]), false
	}
	l.hits[ip] = append(cur, now)
	return 0, true
}
