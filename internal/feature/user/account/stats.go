package account

// Số liệu về tài khoản cho trang Users của /admin.

import (
	"context"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Stats counts the accounts, their favourites and their sessions as of now.
func (s *Service) Stats(ctx context.Context) (db.UserStats, error) {
	return s.store.AdminUserStats(ctx, s.clk.Now())
}

// TopFavourites are the most favourited Pokémon, at most limit.
func (s *Service) TopFavourites(ctx context.Context, limit int) ([]db.FavouritePokemon, error) {
	return s.store.TopFavourites(ctx, limit)
}

// NewUsersPerDay counts the accounts created since, keyed by UTC day (days
// since 1970-01-01). Days without any are absent.
func (s *Service) NewUsersPerDay(ctx context.Context, since time.Time) (map[int64]int64, error) {
	return s.store.NewUsersPerDay(ctx, since.UnixMilli())
}
