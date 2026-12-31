package db

// Trạng thái tải ảnh của từng Pokémon (pokemon.image_status).

import (
	"context"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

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
