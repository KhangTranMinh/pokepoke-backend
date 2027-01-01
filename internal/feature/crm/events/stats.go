package events

// Số liệu về sự kiện cho trang Events của /admin.

import (
	"context"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Counts counts the events of the last 24 hours and 7 days by name and source.
func (s *Service) Counts(ctx context.Context) ([]db.EventCount, error) {
	now := s.clk.Now()
	return s.store.EventCounts(ctx, now.Add(-24*time.Hour).UnixMilli(), now.Add(-7*24*time.Hour).UnixMilli())
}

// Latest are the newest events by the time they happened, of one name and / or
// one source ("" = any).
func (s *Service) Latest(ctx context.Context, name, source string, limit int) ([]db.EventRow, error) {
	return s.store.LatestEvents(ctx, name, source, limit)
}
