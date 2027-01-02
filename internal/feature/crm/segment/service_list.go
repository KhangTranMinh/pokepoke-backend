package segment

import (
	"context"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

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
