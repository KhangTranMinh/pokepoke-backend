package db

// Avatar, khung, giao diện, icon đã chọn (api.md §20). Luật nghiệp vụ ở internal/feature/user/appearance.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Appearance is what an account chose; the zero value is all default.
type Appearance struct {
	AvatarPokemonID int64 // 0 = none
	FrameID         string
	ThemeID         string
	IconID          string
}

func appearance(r sqlc.UserAppearance, err error) (Appearance, error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Appearance{}, nil
	case err != nil:
		return Appearance{}, fmt.Errorf("get appearance: %w", err)
	}
	return Appearance{AvatarPokemonID: r.AvatarPokemonID.Int64, FrameID: r.FrameID, ThemeID: r.ThemeID, IconID: r.IconID}, nil
}

// Appearance returns the choice of userID; all default when they never chose.
func (d *DB) Appearance(ctx context.Context, userID string) (Appearance, error) {
	return appearance(d.ReadQ.GetAppearance(ctx, userID))
}

// AppearanceTx is Appearance inside the caller's transaction.
func AppearanceTx(ctx context.Context, tx *sql.Tx, userID string) (Appearance, error) {
	return appearance(sqlc.New(tx).GetAppearance(ctx, userID))
}

// PutAppearanceTx stores the choice of userID.
func PutAppearanceTx(ctx context.Context, tx *sql.Tx, userID string, a Appearance, nowMillis int64) error {
	err := sqlc.New(tx).PutAppearance(ctx, sqlc.PutAppearanceParams{
		UserID:          userID,
		AvatarPokemonID: sql.NullInt64{Int64: a.AvatarPokemonID, Valid: a.AvatarPokemonID != 0},
		FrameID:         a.FrameID, ThemeID: a.ThemeID, IconID: a.IconID, UpdatedAt: nowMillis,
	})
	if err != nil {
		return fmt.Errorf("put appearance: %w", err)
	}
	return nil
}
