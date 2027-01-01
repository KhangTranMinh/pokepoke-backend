package db

// Số liệu cho trang /admin/operations/users. App không dùng file này; có thể bỏ qua ở lần đọc đầu.

import (
	"context"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// UserStats are the account and favourite totals of the /admin Users page.
type UserStats struct {
	Users, New1d, New7d, New30d int64
	Favourites                  int64
	UsersWithFavourites         int64
	ActiveSessions              int64 // not expired
	SignedInUsers               int64 // users with an active session
}

// AdminUserStats counts accounts, favourites and sessions as of now.
func (d *DB) AdminUserStats(ctx context.Context, now time.Time) (UserStats, error) {
	var s UserStats
	u, err := d.ReadQ.AdminUserCounts(ctx, sqlc.AdminUserCountsParams{
		Since1d:  now.Add(-24 * time.Hour).UnixMilli(),
		Since7d:  now.Add(-7 * 24 * time.Hour).UnixMilli(),
		Since30d: now.Add(-30 * 24 * time.Hour).UnixMilli(),
	})
	if err != nil {
		return s, fmt.Errorf("count users: %w", err)
	}
	f, err := d.ReadQ.AdminFavouriteCounts(ctx)
	if err != nil {
		return s, fmt.Errorf("count favourites: %w", err)
	}
	ss, err := d.ReadQ.AdminSessionCounts(ctx, now.UnixMilli())
	if err != nil {
		return s, fmt.Errorf("count sessions: %w", err)
	}
	return UserStats{
		Users: u.Total, New1d: u.New1d, New7d: u.New7d, New30d: u.New30d,
		Favourites: f.Favourites, UsersWithFavourites: f.Users,
		ActiveSessions: ss.Sessions, SignedInUsers: ss.Users,
	}, nil
}

// FavouritePokemon is a Pokémon and the number of users who have it as a favourite.
type FavouritePokemon struct {
	ID    int64
	Name  string
	Count int64
}

// TopFavourites returns the most favourited Pokémon, at most limit.
func (d *DB) TopFavourites(ctx context.Context, limit int) ([]FavouritePokemon, error) {
	rows, err := d.ReadQ.TopFavourites(ctx, int64(limit))
	if err != nil {
		return nil, fmt.Errorf("top favourites: %w", err)
	}
	out := make([]FavouritePokemon, len(rows))
	for i, r := range rows {
		out[i] = FavouritePokemon{ID: r.ID, Name: r.Name, Count: r.N}
	}
	return out, nil
}

// NewUsersPerDay counts accounts created since (epoch millis), keyed by UTC day
// (days since 1970-01-01). Days without any are absent.
func (d *DB) NewUsersPerDay(ctx context.Context, sinceMillis int64) (map[int64]int64, error) {
	rows, err := d.ReadQ.UsersCreatedPerDay(ctx, sinceMillis)
	if err != nil {
		return nil, fmt.Errorf("users per day: %w", err)
	}
	out := make(map[int64]int64, len(rows))
	for _, r := range rows {
		out[r.Day] = r.N
	}
	return out, nil
}

// NewInstallationsPerDay is NewUsersPerDay for first heartbeats of installations.
func (d *DB) NewInstallationsPerDay(ctx context.Context, sinceMillis int64) (map[int64]int64, error) {
	rows, err := d.ReadQ.InstallationsFirstSeenPerDay(ctx, sinceMillis)
	if err != nil {
		return nil, fmt.Errorf("installations per day: %w", err)
	}
	out := make(map[int64]int64, len(rows))
	for _, r := range rows {
		out[r.Day] = r.N
	}
	return out, nil
}
