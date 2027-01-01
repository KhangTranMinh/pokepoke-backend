package heartbeat

// Số liệu về các bản cài cho /admin.

import (
	"context"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// CountActive counts the installations that sent a heartbeat within the last d.
func (s *Service) CountActive(ctx context.Context, d time.Duration) (int64, error) {
	return s.store.CountActiveInstallations(ctx, s.clock.Now().Add(-d).UnixMilli())
}

// Breakdown counts the installations by platform, flavor and app version.
func (s *Service) Breakdown(ctx context.Context) ([]db.BreakdownRow, error) {
	return s.store.InstallationBreakdown(ctx, s.clock.Now())
}

// List is one page of the installations, the latest heartbeat first, and how
// many there are. Empty platform / flavor mean any.
func (s *Service) List(ctx context.Context, platform, flavor string, limit, offset int) ([]db.InstallationRow, int64, error) {
	return s.store.ListInstallations(ctx, platform, flavor, limit, offset)
}

// NewPerDay counts the first heartbeats since, keyed by UTC day (days since
// 1970-01-01). Days without any are absent.
func (s *Service) NewPerDay(ctx context.Context, since time.Time) (map[int64]int64, error) {
	return s.store.NewInstallationsPerDay(ctx, since.UnixMilli())
}
