package pokemon

// Tình trạng danh mục cho trang Overview của /admin.

import (
	"context"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Synced reports whether the catalog has been synced at least once, which is
// what /health/ready asks.
func (s *Service) Synced(ctx context.Context) (bool, error) { return s.store.CatalogSynced(ctx) }

// Stats counts the Pokémon and their images.
func (s *Service) Stats(ctx context.Context) (db.CatalogStats, error) {
	return s.store.AdminCatalogStats(ctx)
}
