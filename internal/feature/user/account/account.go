// Package account finds and counts user accounts for the operator (/admin).
package account

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	GetUser(ctx context.Context, id string) (db.User, bool, error)
	GetUserByEmail(ctx context.Context, email string) (db.User, bool, error)
	AdminUserStats(ctx context.Context, now time.Time) (db.UserStats, error)
	TopFavourites(ctx context.Context, limit int) ([]db.FavouritePokemon, error)
	NewUsersPerDay(ctx context.Context, sinceMillis int64) (map[int64]int64, error)
}

// Service finds and counts accounts.
type Service struct {
	store Store
	clk   clock.Clock
}

// NewService builds the service.
func NewService(store Store, clk clock.Clock) *Service { return &Service{store: store, clk: clk} }

// UserByEmail finds an account by its exact email; false when there is none.
func (s *Service) UserByEmail(ctx context.Context, email string) (db.User, bool, error) {
	u, ok, err := s.store.GetUserByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		return db.User{}, false, fmt.Errorf("find user by email: %w", err)
	}
	return u, ok, nil
}

// User returns an account by id; false when there is none.
func (s *Service) User(ctx context.Context, id string) (db.User, bool, error) {
	u, ok, err := s.store.GetUser(ctx, id)
	if err != nil {
		return db.User{}, false, fmt.Errorf("find user: %w", err)
	}
	return u, ok, nil
}
