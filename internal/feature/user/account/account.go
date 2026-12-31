// Package account finds user accounts for the operator (/admin).
package account

import (
	"context"
	"fmt"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	GetUser(ctx context.Context, id string) (db.User, bool, error)
	GetUserByEmail(ctx context.Context, email string) (db.User, bool, error)
}

// Service finds accounts.
type Service struct{ store Store }

// NewService builds the service.
func NewService(store Store) *Service { return &Service{store: store} }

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
