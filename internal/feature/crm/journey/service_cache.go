package journey

// Đọc sự kiện có giới hạn và giữ kết quả phân tích 5 phút.

import (
	"context"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

type cached struct {
	at    time.Time
	value any
}

// Computed is when a result was made and whether it saw every event.
type Computed struct {
	At        time.Time
	Truncated bool // only the newest MaxRows events of the range were analysed
	Events    int  // analysed
}

func (s *Service) load(ctx context.Context, f Filter, since, until int64, names []string) ([]db.JourneyEvent, Computed, error) {
	lo, hi := f.demoRange()
	evs, err := s.store.JourneyEvents(ctx, db.JourneyQuery{Since: since, Until: until, Names: names, DemoMin: lo, DemoMax: hi, Limit: s.maxRows + 1})
	if err != nil {
		return nil, Computed{}, err
	}
	c := Computed{At: s.clk.Now()}
	if len(evs) > s.maxRows {
		evs, c.Truncated = evs[:s.maxRows], true
	}
	c.Events = len(evs)
	sortEvents(evs)
	return evs, c, nil
}

func (s *Service) lookup(key string) (any, bool, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cache[key]
	if ok && s.clk.Now().Sub(c.at) < CacheTTL {
		return c.value, true, s.writes
	}
	return nil, false, s.writes
}

func (s *Service) cachedOr(ctx context.Context, key string, compute func(context.Context) (any, error)) (any, error) {
	if v, ok, _ := s.lookup(key); ok {
		return v, nil
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	select {
	case s.compute <- struct{}{}:
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for another analysis: %w", ctx.Err())
	}
	defer func() { <-s.compute }()
	v, ok, writes := s.lookup(key)
	if ok {
		return v, nil
	}
	v, err := compute(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writes == writes {
		if len(s.cache) >= cacheEntries {
			clear(s.cache)
		}
		s.cache[key] = cached{at: s.clk.Now(), value: v}
	}
	return v, nil
}

// forget drops every cached result.
func (s *Service) forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes++
	clear(s.cache)
}
