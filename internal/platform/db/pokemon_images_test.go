package db

import "testing"

func TestImageStatusStore(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	if err := d.ApplyCatalog(ctx, []CatalogItem{{30, "c"}, {10, "a"}, {20, "b"}}, 1); err != nil {
		t.Fatal(err)
	}
	ids, err := d.PendingImageIDs(ctx, 10)
	if err != nil || len(ids) != 3 || ids[0] != 30 || ids[1] != 10 { // catalog (position) order
		t.Fatalf("%v %v", ids, err)
	}
	if err := d.SetImageStatus(ctx, 30, "cached"); err != nil {
		t.Fatal(err)
	}
	if ids, _ := d.PendingImageIDs(ctx, 1); len(ids) != 1 || ids[0] != 10 {
		t.Fatalf("%v", ids)
	}
	if p, _, _ := d.FindPokemon(ctx, 30); p.ImageStatus != "cached" {
		t.Fatalf("%+v", p)
	}
}
