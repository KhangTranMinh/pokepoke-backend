package journey

// Đọc sự kiện có giới hạn, tính trong Go, giữ kết quả 5 phút. Chỉ dùng pool đọc: không bao giờ giữ kết nối
// ghi duy nhất của SQLite để phân tích.

import (
	"context"
	"database/sql"
	"sync"
	"time"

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
