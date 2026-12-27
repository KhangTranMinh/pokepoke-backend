package segment

// Lưu / xóa nhóm (kèm lịch sử trong cùng transaction) và hỏi "ai thuộc nhóm": đếm, mẫu, thành viên theo trang,
// một user. Đọc bằng pool đọc, có giới hạn thời gian, một lần tính một lúc (unit có MemoryMax=200M).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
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

// InUseError refuses to delete a segment that something uses.
type InUseError struct{ By []string }

func (e InUseError) Error() string { return "segment: used by " + strings.Join(e.By, ", ") }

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

// List returns every segment by name.
func (s *Service) List(ctx context.Context) ([]Segment, error) {
	rows, err := s.store.Segments(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Segment, len(rows))
	for i, r := range rows {
		out[i] = fromRow(r)
	}
	return out, nil
}

// Get returns one segment or ErrNotFound.
func (s *Service) Get(ctx context.Context, id int64) (Segment, error) {
	r, found, err := s.store.Segment(ctx, id)
	if err != nil {
		return Segment{}, err
	}
	if !found {
		return Segment{}, ErrNotFound
	}
	return fromRow(r), nil
}

// History returns the newest changes of segment id (0 = of all).
func (s *Service) History(ctx context.Context, id int64, limit int) ([]db.SegmentChange, error) {
	return s.store.SegmentHistory(ctx, id, limit)
}

// Change is a segment to store.
type Change struct {
	ID         int64 // 0 = a new one
	Revision   int64 // of the segment the form was made from
	Name       string
	Definition Definition
	Actor      string
	RequestID  string
}

// Save creates or changes a segment and returns its id. Saving what is already
// stored writes nothing.
func (s *Service) Save(ctx context.Context, c Change) (int64, error) {
	if err := ValidName(c.Name); err != nil {
		return 0, fmt.Errorf("segment name: %w", err)
	}
	def, err := c.Definition.Encode()
	if err != nil {
		return 0, err
	}
	id, now := c.ID, s.clk.Now().UnixMilli()
	err = s.store.InTx(ctx, func(tx *sql.Tx) error {
		var old db.Segment
		if c.ID != 0 {
			var found bool
			if old, found, err = db.SegmentTx(ctx, tx, c.ID); err != nil {
				return err
			} else if !found {
				return ErrNotFound
			}
			if old.Revision != c.Revision {
				return ErrStale
			}
			if old.Name == c.Name && old.Definition == def {
				return nil
			}
		}
		if taken, err := db.SegmentNameTakenTx(ctx, tx, c.Name, c.ID); err != nil {
			return err
		} else if taken {
			return ErrNameTaken
		}
		h := db.SegmentChange{Action: db.SegmentUpdated, OldName: old.Name, OldValue: old.Definition, NewName: c.Name, NewValue: def,
			ChangedAt: now, ChangedBy: c.Actor, RequestID: c.RequestID}
		if c.ID == 0 {
			n, err := db.CountSegmentsTx(ctx, tx)
			if err != nil {
				return err
			}
			if n >= MaxSegments {
				return ErrTooMany
			}
			if id, err = db.InsertSegmentTx(ctx, tx, c.Name, def, c.Actor, now); err != nil {
				return err
			}
			h.Action = db.SegmentCreated
		} else if err := db.UpdateSegmentTx(ctx, tx, c.ID, c.Name, def, c.Actor, now); err != nil {
			return err
		}
		h.SegmentID = id
		return db.InsertSegmentHistoryTx(ctx, tx, h)
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// UsedBy lists what uses segment id; empty = it can be deleted.
func (s *Service) UsedBy(ctx context.Context, id int64) ([]string, error) {
	if s.usedBy == nil {
		return nil, nil
	}
	var by []string
	err := s.store.InTx(ctx, func(tx *sql.Tx) (err error) {
		by, err = s.usedBy(ctx, tx, id)
		return err
	})
	return by, err
}

// Delete removes a segment, unless something uses it (InUseError).
func (s *Service) Delete(ctx context.Context, id, revision int64, actor, requestID string) error {
	return s.store.InTx(ctx, func(tx *sql.Tx) error {
		old, found, err := db.SegmentTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if !found {
			return ErrNotFound
		}
		if old.Revision != revision {
			return ErrStale
		}
		if s.usedBy != nil {
			by, err := s.usedBy(ctx, tx, id)
			if err != nil {
				return err
			}
			if len(by) > 0 {
				return InUseError{By: by}
			}
		}
		if err := db.DeleteSegmentTx(ctx, tx, id); err != nil {
			return err
		}
		return db.InsertSegmentHistoryTx(ctx, tx, db.SegmentChange{SegmentID: id, Action: db.SegmentDeleted,
			OldName: old.Name, OldValue: old.Definition, ChangedAt: s.clk.Now().UnixMilli(), ChangedBy: actor, RequestID: requestID})
	})
}

// filter builds the SQL of d as of at.
func (s *Service) filter(ctx context.Context, d Definition, at time.Time) (db.SegmentFilter, error) {
	var versions []string
	if asksFor(d.Root, TypeAppVersion) {
		var err error
		if versions, err = s.store.AppVersions(ctx, maxVersions+1); err != nil {
			return db.SegmentFilter{}, err
		}
	}
	if len(versions) > maxVersions {
		return db.SegmentFilter{}, fmt.Errorf("more than %d app versions", maxVersions)
	}
	return compile(d, at, versions)
}

// asksFor reports whether a condition of this type is in n.
func asksFor(n Node, typ string) bool {
	return n.Type == typ || slices.ContainsFunc(n.Items, func(item Node) bool { return asksFor(item, typ) })
}

// run bounds the time and lets one evaluation at a time use the database.
func (s *Service) run(ctx context.Context, fn func(ctx context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	select {
	case s.compute <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("waiting for another segment count: %w", ctx.Err())
	}
	defer func() { <-s.compute }()
	return fn(ctx)
}

// Counts is how many accounts match, at one moment.
type Counts struct {
	db.SegmentCounts
	At time.Time
}

// Count counts the accounts that match d now.
func (s *Service) Count(ctx context.Context, d Definition) (Counts, error) {
	out := Counts{At: s.clk.Now()}
	err := s.run(ctx, func(ctx context.Context) error {
		f, err := s.filter(ctx, d, out.At)
		if err != nil {
			return err
		}
		out.SegmentCounts, err = s.store.CountSegment(ctx, f, pushReachable)
		return err
	})
	return out, err
}

// Sample returns the first limit accounts that match d now, demo ones included.
func (s *Service) Sample(ctx context.Context, d Definition, limit int) ([]db.SegmentMember, error) {
	var out []db.SegmentMember
	err := s.run(ctx, func(ctx context.Context) error {
		f, err := s.filter(ctx, d, s.clk.Now())
		if err != nil {
			return err
		}
		out, err = s.store.SegmentMembers(ctx, f, pushReachable, "", true, limit)
		return err
	})
	return out, err
}

// Members returns one page of the REAL accounts that match d as of at, ordered
// by account id: at most limit (up to MaxPage), those after the id after (""
// = the start). A page shorter than limit is the last one. Keep at between the
// pages, so that "in the last N days" means the same on all of them. Demo
// accounts are never members here.
func (s *Service) Members(ctx context.Context, d Definition, at time.Time, after string, limit int) ([]db.SegmentMember, error) {
	if limit < 1 || limit > MaxPage {
		return nil, fmt.Errorf("a page has 1 to %d members, not %d", MaxPage, limit)
	}
	var out []db.SegmentMember
	err := s.run(ctx, func(ctx context.Context) error {
		f, err := s.filter(ctx, d, at)
		if err != nil {
			return err
		}
		out, err = s.store.SegmentMembers(ctx, f, pushReachable, after, false, limit)
		return err
	})
	return out, err
}

// IsMember reports whether the real account userID matches d now. It does not
// wait for the counts of the dashboard.
func (s *Service) IsMember(ctx context.Context, d Definition, userID string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	f, err := s.filter(ctx, d, s.clk.Now())
	if err != nil {
		return false, err
	}
	return s.store.InSegment(ctx, f, userID)
}
