package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// ErrFavouriteLimit means the user already has the maximum number of favourites.
var ErrFavouriteLimit = errors.New("db: favourite limit reached")

// FavouriteRow is a favourite with its Pokémon, as listed to the user.
type FavouriteRow struct {
	ListedPokemon
	AddedAt int64 // epoch millis
}

// AddFavourite adds pokemonID to the user's favourites in one write
// transaction. Adding an existing favourite changes nothing (added_at is
// kept). A new one beyond limit is ErrFavouriteLimit.
func (d *DB) AddFavourite(ctx context.Context, userID string, pokemonID, nowMillis int64, limit int) (err error) {
	// Kiểm tra số lượng và thêm mới phải nằm chung transaction: nếu tách ra, hai request cùng lúc
	// có thể cùng thấy "còn chỗ" rồi cùng thêm, vượt giới hạn.
	tx, err := d.Write.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin favourite tx: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback() // the original error is what matters
		}
	}()
	q := d.WriteQ.WithTx(tx)
	if _, gerr := q.GetFavouriteAddedAt(ctx, sqlc.GetFavouriteAddedAtParams{UserID: userID, PokemonID: pokemonID}); gerr == nil {
		return tx.Commit() // already a favourite: keep added_at
	} else if !errors.Is(gerr, sql.ErrNoRows) {
		return fmt.Errorf("get favourite: %w", gerr)
	}
	n, err := q.CountFavourites(ctx, userID)
	if err != nil {
		return fmt.Errorf("count favourites: %w", err)
	}
	if int(n) >= limit {
		err = ErrFavouriteLimit
		return err
	}
	if err = q.InsertFavourite(ctx, sqlc.InsertFavouriteParams{UserID: userID, PokemonID: pokemonID, AddedAt: nowMillis}); err != nil {
		return fmt.Errorf("insert favourite: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit favourite tx: %w", err)
	}
	return nil
}

// RemoveFavourite deletes a favourite; removing a missing one is not an error.
func (d *DB) RemoveFavourite(ctx context.Context, userID string, pokemonID int64) error {
	if err := d.WriteQ.DeleteFavourite(ctx, sqlc.DeleteFavouriteParams{UserID: userID, PokemonID: pokemonID}); err != nil {
		return fmt.Errorf("delete favourite: %w", err)
	}
	return nil
}

// ListFavourites returns the user's favourites, newest first.
func (d *DB) ListFavourites(ctx context.Context, userID string) ([]FavouriteRow, error) {
	rows, err := d.ReadQ.ListFavourites(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list favourites: %w", err)
	}
	out := make([]FavouriteRow, len(rows))
	for i, r := range rows {
		out[i] = FavouriteRow{ListedPokemon: ListedPokemon{ID: r.ID, Name: r.Name, Types: r.Types, ImageStatus: r.ImageStatus}, AddedAt: r.AddedAt}
	}
	return out, nil
}
