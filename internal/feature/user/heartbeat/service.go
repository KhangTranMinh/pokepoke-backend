// Package heartbeat implements the client heartbeat (docs/api.md §11,
// docs/design.md §8b): apps report "I am active" so the dashboard can count
// installations by platform / flavor / version. Authentication is optional:
// a valid access token attaches the user, anything else is anonymous.
package heartbeat

// App gọi POST /v1/heartbeat để báo "bản cài này còn hoạt động"; dashboard đếm số thiết bị theo phiên bản.
// Một kiểu analytics tối giản, tự làm.

import (
	"context"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Retention is how long an installation may stay silent before it is deleted.
const Retention = 90 * 24 * time.Hour

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	UpsertInstallation(ctx context.Context, in db.Installation, nowMillis int64) error
	DeleteInstallationsSeenBefore(ctx context.Context, cutoff int64) (int64, error)
	CountActiveInstallations(ctx context.Context, sinceMillis int64) (int64, error)
	InstallationBreakdown(ctx context.Context, now time.Time) ([]db.BreakdownRow, error)
	ListInstallations(ctx context.Context, platform, flavor string, limit, offset int) ([]db.InstallationRow, int64, error)
	NewInstallationsPerDay(ctx context.Context, sinceMillis int64) (map[int64]int64, error)
}

// Service implements the heartbeat use cases.
type Service struct {
	store Store
	clock clock.Clock
}

// NewService builds the service.
func NewService(store Store, clk clock.Clock) *Service {
	return &Service{store: store, clock: clk}
}

// Record upserts the installation (first_seen_at is kept). userID "" = anonymous.
func (s *Service) Record(ctx context.Context, in db.Installation, userID string) error {
	in.UserID = userID
	return s.store.UpsertInstallation(ctx, in, s.clock.Now().UnixMilli())
}

// CleanupExpired deletes installations silent for more than Retention.
func (s *Service) CleanupExpired(ctx context.Context) (int64, error) {
	return s.store.DeleteInstallationsSeenBefore(ctx, s.clock.Now().Add(-Retention).UnixMilli())
}
