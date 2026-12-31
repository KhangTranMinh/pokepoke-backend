package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// CatalogItem is one entry of the PokeAPI catalog; its position is its index
// in the slice given to ApplyCatalog.
type CatalogItem struct {
	ID   int64
	Name string
}

// ListedPokemon is one row of a catalog page.
type ListedPokemon struct {
	ID          int64
	Name        string
	Types       string // JSON array text from pokemon.types
	ImageStatus string
}

// ApplyCatalog stores the catalog in ONE write transaction (docs/design.md §5.1):
//
//  1. every item moves to the hidden position -id (position is UNIQUE, so
//     this frees all non-negative positions and makes reorders safe);
//  2. every returned item is upserted with position = its index; types and
//     image_status are left untouched;
//  3. sync_state[catalog_synced_at] = nowMillis.
//
// Items not returned stay at -id: hidden, never deleted. Duplicate ids keep
// the first occurrence. Readers never see the intermediate state.
func (d *DB) ApplyCatalog(ctx context.Context, items []CatalogItem, nowMillis int64) (err error) {
	// Transaction (@Transaction của Room): tất cả thành công hoặc không có gì thay đổi.
	// Mẫu này dùng khắp package: BeginTx -> defer Rollback nếu lỗi -> Commit ở cuối.
	// `err` là giá trị trả về có tên, nên defer đọc được lỗi cuối cùng của hàm.
	tx, err := d.Write.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin catalog tx: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback() // the original error is what matters
		}
	}()
	q := d.WriteQ.WithTx(tx)

	// Ẩn hết rồi hiện lại từng con có trong danh sách mới. Con nào PokeAPI đã bỏ sẽ ở lại trạng thái ẩn,
	// không xóa vì có thể đang nằm trong favourite của user.
	if err = q.HideAllPokemon(ctx); err != nil {
		return fmt.Errorf("hide catalog: %w", err)
	}
	seen := make(map[int64]struct{}, len(items))
	var pos int64
	for _, it := range items {
		if _, dup := seen[it.ID]; dup {
			continue
		}
		seen[it.ID] = struct{}{}
		if err = q.UpsertPokemon(ctx, sqlc.UpsertPokemonParams{ID: it.ID, Name: it.Name, Position: pos, UpdatedAt: nowMillis}); err != nil {
			return fmt.Errorf("upsert pokemon %d: %w", it.ID, err)
		}
		pos++
	}
	if err = q.SetSyncState(ctx, sqlc.SetSyncStateParams{Key: CatalogSyncedKey, Value: strconv.FormatInt(nowMillis, 10), UpdatedAt: nowMillis}); err != nil {
		return fmt.Errorf("write sync state: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit catalog tx: %w", err)
	}
	return nil
}

// CatalogSyncedAt returns the epoch millis of the last successful catalog
// sync; ok is false if it never happened.
func (d *DB) CatalogSyncedAt(ctx context.Context) (millis int64, ok bool, err error) {
	row, err := d.ReadQ.GetSyncState(ctx, CatalogSyncedKey)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, false, nil
	case err != nil:
		return 0, false, fmt.Errorf("read sync state: %w", err)
	}
	millis, err = strconv.ParseInt(row.Value, 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("parse %s %q: %w", CatalogSyncedKey, row.Value, err)
	}
	return millis, true, nil
}

// ListVisible returns visible pokemon (position >= 0) ordered by position,
// plus the total number of visible items.
func (d *DB) ListVisible(ctx context.Context, offset, limit int) ([]ListedPokemon, int, error) {
	total, err := d.ReadQ.CountVisiblePokemon(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("count visible pokemon: %w", err)
	}
	rows, err := d.ReadQ.ListVisiblePokemon(ctx, sqlc.ListVisiblePokemonParams{Limit: int64(limit), Offset: int64(offset)})
	if err != nil {
		return nil, 0, fmt.Errorf("list visible pokemon: %w", err)
	}
	out := make([]ListedPokemon, len(rows))
	for i, r := range rows {
		out[i] = ListedPokemon{ID: r.ID, Name: r.Name, Types: r.Types, ImageStatus: r.ImageStatus}
	}
	return out, int(total), nil
}
