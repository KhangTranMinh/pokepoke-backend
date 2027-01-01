// Package favourite implements the user's favourite Pokémon (docs/api.md §6,
// docs/design.md §8): the server is the source of truth, PUT / DELETE are
// idempotent, the list is newest first.
package favourite

// Tính năng nhỏ nhất có đủ handler (http.go) và service: đọc sau internal/feature/pokemon để thấy trọn một luồng
// có đăng nhập. Muốn thêm tính năng mới thì bắt chước package này.
//
// Idempotent = gọi một lần hay nhiều lần kết quả như nhau. Nhờ vậy app có thể cập nhật UI trước (optimistic)
// và retry thoải mái khi mạng chập chờn.

import (
	"context"
	"errors"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

// MaxFavourites is the per-user limit (design.md §8).
const MaxFavourites = 2000

// Errors mapped to api.md §7 codes.
var (
	ErrPokemonNotFound = errors.New("favourite: pokemon not found")
	ErrLimitReached    = errors.New("favourite: limit reached")
)

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	GetUser(ctx context.Context, id string) (db.User, bool, error)
	FindPokemon(ctx context.Context, id int64) (db.PokemonRecord, bool, error)
	AddFavourite(ctx context.Context, userID string, pokemonID, nowMillis int64, limit int) error
	RemoveFavourite(ctx context.Context, userID string, pokemonID int64) error
	ListFavourites(ctx context.Context, userID string) ([]db.FavouriteRow, error)
}

// ItemBuilder turns a catalog row into a list item with image URLs (*pokemon.Service).
type ItemBuilder interface {
	ItemOf(r db.ListedPokemon) pokemon.Item
}

// Entry is one favourite in the list response.
type Entry struct {
	Pokemon pokemon.Item `json:"pokemon"`
	AddedAt string       `json:"addedAt"`
}

// Service implements the favourite use cases.
type Service struct {
	store Store
	items ItemBuilder
	clock clock.Clock
	limit int
}

// NewService builds the service with the default limit.
func NewService(store Store, items ItemBuilder, clk clock.Clock) *Service {
	return &Service{store: store, items: items, clock: clk, limit: MaxFavourites}
}

// requireUser is auth.ErrUnauthorized if the user of a still-valid access token
// has been deleted (access tokens are not checked against the database).
func (s *Service) requireUser(ctx context.Context, userID string) error {
	_, ok, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	if !ok {
		return auth.ErrUnauthorized
	}
	return nil
}

// Add makes pokemonID a favourite (no-op if it already is; added_at is kept).
// Unknown or hidden ids are ErrPokemonNotFound, the 2,001st is ErrLimitReached.
func (s *Service) Add(ctx context.Context, userID string, pokemonID int64) error {
	if err := s.requireUser(ctx, userID); err != nil {
		return err
	}
	rec, ok, err := s.store.FindPokemon(ctx, pokemonID)
	if err != nil {
		return err
	}
	if !ok || !rec.Visible {
		return ErrPokemonNotFound
	}
	if err := s.store.AddFavourite(ctx, userID, pokemonID, s.clock.Now().UnixMilli(), s.limit); err != nil {
		if errors.Is(err, db.ErrFavouriteLimit) {
			return ErrLimitReached
		}
		// The user may have been deleted since the check above (foreign key).
		if uerr := s.requireUser(ctx, userID); errors.Is(uerr, auth.ErrUnauthorized) {
			return uerr
		}
		return err
	}
	return nil
}

// Remove deletes a favourite; removing one that is not there succeeds.
func (s *Service) Remove(ctx context.Context, userID string, pokemonID int64) error {
	if err := s.requireUser(ctx, userID); err != nil {
		return err
	}
	return s.store.RemoveFavourite(ctx, userID, pokemonID)
}

// List returns the user's favourites, newest first. Pokémon that later left
// the catalog are still listed (their rows are kept).
func (s *Service) List(ctx context.Context, userID string) ([]Entry, error) {
	if err := s.requireUser(ctx, userID); err != nil {
		return nil, err
	}
	rows, err := s.store.ListFavourites(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, len(rows))
	for i, r := range rows {
		out[i] = Entry{Pokemon: s.items.ItemOf(r.ListedPokemon), AddedAt: text.ISOMillis(r.AddedAt)}
	}
	return out, nil
}
