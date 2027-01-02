package segment

// Lưu / xóa nhóm, kèm lịch sử trong cùng transaction.

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Bounds of the service.
const (
	// MaxSegments is the most segments that can be saved.
	MaxSegments = 500
	// MaxPage is the most members of one page of Members.
	MaxPage      = 1000
	queryTimeout = 5 * time.Second
	maxVersions  = 20_000
)

// Errors of the service.
var (
	ErrNotFound  = errors.New("segment: no such segment")
	ErrNameTaken = errors.New("segment: another segment has this name")
	ErrStale     = errors.New("segment: changed since the form was opened")
	ErrTooMany   = errors.New("segment: too many segments")
)

// Store is the persistence of the package (implemented by *db.DB).
type Store interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	Segments(ctx context.Context) ([]db.Segment, error)
	Segment(ctx context.Context, id int64) (db.Segment, bool, error)
	SegmentHistory(ctx context.Context, id int64, limit int) ([]db.SegmentChange, error)
	AppVersions(ctx context.Context, limit int) ([]string, error)
	CountSegment(ctx context.Context, f db.SegmentFilter, push string) (db.SegmentCounts, error)
	SegmentMembers(ctx context.Context, f db.SegmentFilter, push, after string, withDemo bool, limit int) ([]db.SegmentMember, error)
	InSegment(ctx context.Context, f db.SegmentFilter, userID string) (bool, error)
}

// Segment is a saved segment. Err is set when its conditions can not be read:
// Definition is then empty and nothing can be asked about it.
type Segment struct {
	ID, Revision         int64
	Name                 string
	Definition           Definition
	Err                  error
	CreatedAt, UpdatedAt int64
	CreatedBy, UpdatedBy string
}

// Service keeps segments and evaluates them.
type Service struct {
	store   Store
	clk     clock.Clock
	usedBy  func(ctx context.Context, tx *sql.Tx, id int64) ([]string, error)
	compute chan struct{} // one count or sample at a time
}

// Option changes a Service.
type Option func(*Service)

// WithUsage says what uses a segment (the campaigns of B41): Delete refuses
// while it returns something. It reads in the transaction of the delete.
func WithUsage(f func(ctx context.Context, tx *sql.Tx, id int64) ([]string, error)) Option {
	return func(s *Service) { s.usedBy = f }
}

// NewService builds the service.
func NewService(store Store, clk clock.Clock, opts ...Option) *Service {
	s := &Service{store: store, clk: clk, compute: make(chan struct{}, 1)}
	for _, o := range opts {
		o(s)
	}
	return s
}

func fromRow(r db.Segment) Segment {
	s := Segment{ID: r.ID, Revision: r.Revision, Name: r.Name, CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy, UpdatedAt: r.UpdatedAt, UpdatedBy: r.UpdatedBy}
	s.Definition, s.Err = Decode(r.Definition)
	return s
}
