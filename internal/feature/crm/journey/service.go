package journey

// Đọc sự kiện có giới hạn, tính trong Go, giữ kết quả 5 phút. Chỉ dùng pool đọc: không bao giờ giữ kết nối
// ghi duy nhất của SQLite để phân tích.

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Bounds of an analysis.
const (
	// MaxRows is the most events one flow or funnel loads: the newest ones. The
	// server runs with MemoryMax=200M.
	MaxRows = 100_000
	// TimelineRows is the events of one page of a timeline.
	TimelineRows = 200
	// CacheTTL is how long a flow or funnel is reused (docs/design.md §13.8).
	CacheTTL     = 5 * time.Minute
	cacheEntries = 32
	queryTimeout = 10 * time.Second
)

// Store is the persistence of the package (implemented by *db.DB).
type Store interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	JourneyEvents(ctx context.Context, q db.JourneyQuery) ([]db.JourneyEvent, error)
	UserTimeline(ctx context.Context, userID string, since, beforeAt int64, beforeID string, limit int) ([]db.TimelineEvent, error)
	LastUserEventAt(ctx context.Context, userID, name string) (int64, error)
	UserDevices(ctx context.Context, userID string) ([]db.UserDevice, error)
	DemoCounts(ctx context.Context) (users, events int64, err error)
	DeleteDemoBatch(ctx context.Context, limit int) (int64, error)
}

// Service runs the analyses.
type Service struct {
	store   Store
	clk     clock.Clock
	maxRows int

	// One analysis at a time: it bounds the memory in use and lets a second
	// request for the same numbers find them in the cache.
	compute chan struct{}
	mu      sync.Mutex
	cache   map[string]cached
	writes  int // of demo data: a result computed before one is not cached

	demo sync.Mutex // one generation or removal at a time
}

type cached struct {
	at    time.Time
	value any
}

// Option changes a Service.
type Option func(*Service)

// WithMaxRows lowers MaxRows (tests).
func WithMaxRows(n int) Option { return func(s *Service) { s.maxRows = n } }

// NewService builds the service.
func NewService(store Store, clk clock.Clock, opts ...Option) *Service {
	s := &Service{store: store, clk: clk, maxRows: MaxRows, compute: make(chan struct{}, 1), cache: map[string]cached{}}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Computed is when a result was made and whether it saw every event.
type Computed struct {
	At        time.Time
	Truncated bool // only the newest MaxRows events of the range were analysed
	Events    int  // analysed
}

// FlowResult is a flow diagram and how it was made.
type FlowResult struct {
	Computed
	*Flow
}

// Flow follows the visits of the range that contain anchor.
func (s *Service) Flow(ctx context.Context, f Filter, anchor string, reverse bool) (FlowResult, error) {
	key := strings.Join([]string{"flow", f.From, f.To, f.Platform, f.Data, anchor, strconv.FormatBool(reverse)}, "|")
	v, err := s.cachedOr(ctx, key, func(ctx context.Context) (any, error) {
		since, until := f.Bounds()
		evs, c, err := s.load(ctx, f, since, until, events.Names())
		if err != nil {
			return nil, err
		}
		return FlowResult{Computed: c, Flow: buildFlow(evs, anchor, reverse, f.Platform)}, nil
	})
	if err != nil {
		return FlowResult{}, err
	}
	return v.(FlowResult), nil
}

// FunnelResult is a funnel and how it was made.
type FunnelResult struct {
	Computed
	*Funnel
}

// Funnel counts who did the steps in order, step 1 inside the range and the
// others within window of it (they may fall after the range).
func (s *Service) Funnel(ctx context.Context, f Filter, steps []string, window time.Duration) (FunnelResult, error) {
	if len(steps) < FunnelMinSteps || len(steps) > FunnelMaxSteps {
		return FunnelResult{}, fmt.Errorf("a funnel has %d to %d steps, not %d", FunnelMinSteps, FunnelMaxSteps, len(steps))
	}
	key := strings.Join(append([]string{"funnel", f.From, f.To, f.Platform, f.Data, window.String()}, steps...), "|")
	v, err := s.cachedOr(ctx, key, func(ctx context.Context) (any, error) {
		since, until := f.Bounds()
		var names []string
		for _, st := range steps {
			if n := eventName(st); !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
		evs, c, err := s.load(ctx, f, since, min(until+window.Milliseconds(), s.clk.Now().Add(events.MaxFuture).UnixMilli()+1), names)
		if err != nil {
			return nil, err
		}
		return FunnelResult{Computed: c, Funnel: buildFunnel(evs, steps, window, until, f.Platform)}, nil
	})
	if err != nil {
		return FunnelResult{}, err
	}
	return v.(FunnelResult), nil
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

// Cursor is a place in a timeline: the page after it holds older events.
type Cursor struct {
	At int64
	ID string
}

// Timeline is one page of the visits of an account, newest first.
type Timeline struct {
	Visits []Visit
	Older  *Cursor // nil = no older events in the range
}

// Timeline returns the events of userID in the filter's range that are older
// than before (nil = the newest). The platform filter applies per visit.
func (s *Service) Timeline(ctx context.Context, userID string, f Filter, before *Cursor) (Timeline, error) {
	since, until := f.Bounds()
	at, id := until-1, "\U0010FFFF"
	if before != nil && before.At < until {
		at, id = before.At, before.ID
	}
	rows, err := s.store.UserTimeline(ctx, userID, since, at, id, TimelineRows+1)
	if err != nil {
		return Timeline{}, err
	}
	var t Timeline
	if len(rows) > TimelineRows {
		rows = rows[:TimelineRows]
		last := rows[len(rows)-1]
		t.Older = &Cursor{At: last.OccurredAt, ID: last.ID}
	}
	t.Visits = buildVisits(rows, f.Platform)
	return t, nil
}

// Activity is the part of a user profile that journeys know.
type Activity struct {
	LastOpen time.Time // zero = no app_opened kept
	Devices  []db.UserDevice
}

// Activity reads the last app open and the devices of userID.
func (s *Service) Activity(ctx context.Context, userID string) (Activity, error) {
	at, err := s.store.LastUserEventAt(ctx, userID, events.AppOpened)
	if err != nil {
		return Activity{}, err
	}
	devices, err := s.store.UserDevices(ctx, userID)
	if err != nil {
		return Activity{}, err
	}
	a := Activity{Devices: devices}
	if at > 0 {
		a.LastOpen = time.UnixMilli(at)
	}
	return a, nil
}
