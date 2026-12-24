package db

import (
	"path/filepath"
	"testing"
	"time"
)

func TestAdminUserNumbers(t *testing.T) {
	ctx := t.Context()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	empty, err := d.AdminUserStats(ctx, now)
	if err != nil || empty != (UserStats{}) {
		t.Fatalf("empty: %+v, %v", empty, err)
	}

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Write.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.ApplyCatalog(ctx, []CatalogItem{{ID: 1, Name: "bulbasaur"}, {ID: 25, Name: "pikachu"}}, now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	day := 24 * time.Hour
	for id, age := range map[string]time.Duration{"a": time.Hour, "b": 3 * day, "c": 20 * day, "d": 40 * day} {
		exec("INSERT INTO users (id, email, display_name, created_at) VALUES (?, ?, 'n', ?)", id, id+"@example.com", now.Add(-age).UnixMilli())
	}
	for _, f := range []struct {
		user string
		id   int
	}{{"a", 25}, {"b", 25}, {"b", 1}} {
		exec("INSERT INTO favourites (user_id, pokemon_id, added_at) VALUES (?, ?, ?)", f.user, f.id, now.UnixMilli())
	}
	for i, s := range []struct {
		user string
		left time.Duration
	}{{"a", time.Hour}, {"a", day}, {"b", -time.Hour}} {
		exec("INSERT INTO sessions (id, user_id, token_hash, created_at, last_used_at, expires_at) VALUES (?, ?, ?, 0, 0, ?)",
			i, s.user, []byte{byte(i)}, now.Add(s.left).UnixMilli())
	}
	if err := d.UpsertInstallation(ctx, Installation{ID: "x", Platform: "ios", Flavor: "prod"}, now.Add(-day).UnixMilli()); err != nil {
		t.Fatal(err)
	}

	got, err := d.AdminUserStats(ctx, now)
	want := UserStats{Users: 4, New1d: 1, New7d: 2, New30d: 3, Favourites: 3, UsersWithFavourites: 2, ActiveSessions: 2, SignedInUsers: 1}
	if err != nil || got != want {
		t.Fatalf("stats: %+v, %v", got, err)
	}
	top, err := d.TopFavourites(ctx, 10)
	if err != nil || len(top) != 2 || top[0] != (FavouritePokemon{25, "pikachu", 2}) || top[1].Count != 1 {
		t.Fatalf("top: %+v, %v", top, err)
	}
	today := now.Unix() / 86400
	users, err := d.NewUsersPerDay(ctx, now.Add(-30*day).UnixMilli())
	if err != nil || len(users) != 3 || users[today] != 1 || users[today-3] != 1 || users[today-20] != 1 {
		t.Fatalf("users per day: %v, %v", users, err)
	}
	inst, err := d.NewInstallationsPerDay(ctx, now.Add(-30*day).UnixMilli())
	if err != nil || len(inst) != 1 || inst[today-1] != 1 {
		t.Fatalf("installations per day: %v, %v", inst, err)
	}
}
