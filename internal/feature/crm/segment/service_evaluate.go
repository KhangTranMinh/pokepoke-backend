package segment

// Hỏi DB ai thuộc nhóm: đếm, lấy mẫu, liệt kê, kiểm một user. Đọc bằng pool đọc, có giới hạn thời gian, một lần
// tính một lúc (unit có MemoryMax=200M).

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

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
