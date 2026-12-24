package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// PokemonRecord is one catalog row (visible or hidden).
type PokemonRecord struct {
	ListedPokemon
	Visible bool // position >= 0: still in PokeAPI's list
}

// DetailRecord is a stored pokemon_detail row.
type DetailRecord struct {
	Payload   string
	FetchedAt int64 // epoch millis
}

// FindPokemon returns the catalog row of id; ok is false when it is unknown.
//
// Kiểu trả về (giá trị, ok, err) lặp lại khắp package:
//
//	err != nil -> DB hỏng;  ok == false -> không tìm thấy (không phải lỗi).
//
// Kotlin sẽ viết là `PokemonRecord?` cộng với throw.
func (d *DB) FindPokemon(ctx context.Context, id int64) (rec PokemonRecord, ok bool, err error) {
	row, err := d.ReadQ.GetPokemon(ctx, id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return PokemonRecord{}, false, nil
	case err != nil:
		return PokemonRecord{}, false, fmt.Errorf("get pokemon %d: %w", id, err)
	}
	return PokemonRecord{
		ListedPokemon: ListedPokemon{ID: row.ID, Name: row.Name, Types: row.Types, ImageStatus: row.ImageStatus},
		Visible:       row.Position >= 0,
	}, true, nil
}

// GetDetail returns the stored detail of id; ok is false when there is none.
func (d *DB) GetDetail(ctx context.Context, id int64) (rec DetailRecord, ok bool, err error) {
	row, err := d.ReadQ.GetPokemonDetail(ctx, id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return DetailRecord{}, false, nil
	case err != nil:
		return DetailRecord{}, false, fmt.Errorf("get detail %d: %w", id, err)
	}
	return DetailRecord{Payload: row.Payload, FetchedAt: row.FetchedAt}, true, nil
}

// SaveDetail stores the detail payload and updates pokemon.types (JSON array
// text) in ONE write transaction, so the list never shows types the detail
// does not have.
func (d *DB) SaveDetail(ctx context.Context, id int64, payload string, fetchedAt int64, typesJSON string) (err error) {
	tx, err := d.Write.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin detail tx: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback() // the original error is what matters
		}
	}()
	q := d.WriteQ.WithTx(tx)
	if err = q.UpsertPokemonDetail(ctx, sqlc.UpsertPokemonDetailParams{PokemonID: id, Payload: payload, FetchedAt: fetchedAt}); err != nil {
		return fmt.Errorf("upsert detail %d: %w", id, err)
	}
	if err = q.SetPokemonTypes(ctx, sqlc.SetPokemonTypesParams{Types: typesJSON, ID: id}); err != nil {
		return fmt.Errorf("set types %d: %w", id, err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit detail tx: %w", err)
	}
	return nil
}

// MissingDetailIDs returns the visible ids that have no stored detail, in
// catalog order (what the warmup fetches).
func (d *DB) MissingDetailIDs(ctx context.Context) ([]int64, error) {
	ids, err := d.ReadQ.ListVisibleWithoutDetail(ctx)
	if err != nil {
		return nil, fmt.Errorf("list missing details: %w", err)
	}
	return ids, nil
}

// PendingImageIDs returns up to limit visible ids whose image is still
// pending, in catalog order (first page first).
func (d *DB) PendingImageIDs(ctx context.Context, limit int) ([]int64, error) {
	ids, err := d.ReadQ.ListPendingImages(ctx, int64(limit))
	if err != nil {
		return nil, fmt.Errorf("list pending images: %w", err)
	}
	return ids, nil
}

// SetImageStatus sets pokemon.image_status ('pending' | 'cached' | 'missing').
func (d *DB) SetImageStatus(ctx context.Context, id int64, status string) error {
	if err := d.WriteQ.SetImageStatus(ctx, sqlc.SetImageStatusParams{ImageStatus: status, ID: id}); err != nil {
		return fmt.Errorf("set image status %d: %w", id, err)
	}
	return nil
}
