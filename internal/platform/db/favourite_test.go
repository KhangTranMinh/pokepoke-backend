package db

import (
	"errors"
	"testing"
)

func TestFavouriteStore_AddRemoveListLimit(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	if err := d.ApplyCatalog(ctx, []CatalogItem{{1, "a"}, {2, "b"}, {3, "c"}}, 1); err != nil {
		t.Fatal(err)
	}
	if err := d.CreateUser(ctx, NewUser{ID: "u", Email: "u@x.io", DisplayName: "U", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(d.AddFavourite(ctx, "u", 1, 100, 2))
	must(d.AddFavourite(ctx, "u", 1, 999, 2)) // idempotent, keeps 100
	must(d.AddFavourite(ctx, "u", 2, 100, 2)) // same millis: later insert first
	if err := d.AddFavourite(ctx, "u", 3, 300, 2); !errors.Is(err, ErrFavouriteLimit) {
		t.Fatalf("limit: %v", err)
	}
	must(d.AddFavourite(ctx, "u", 2, 400, 2)) // existing at the limit is fine
	if err := d.AddFavourite(ctx, "u", 99, 1, 5); err == nil {
		t.Fatal("unknown pokemon must violate the foreign key")
	}
	rows, err := d.ListFavourites(ctx, "u")
	if err != nil || len(rows) != 2 || rows[0].ID != 2 || rows[1].ID != 1 || rows[1].AddedAt != 100 {
		t.Fatalf("%+v %v", rows, err)
	}
	must(d.RemoveFavourite(ctx, "u", 2))
	must(d.RemoveFavourite(ctx, "u", 2))
	if rows, _ := d.ListFavourites(ctx, "u"); len(rows) != 1 {
		t.Fatalf("%+v", rows)
	}
	if rows, err := d.ListFavourites(ctx, "nobody"); err != nil || len(rows) != 0 {
		t.Fatalf("%+v %v", rows, err)
	}
}
