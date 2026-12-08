package db

import "testing"

func TestDetailStore_SaveUpdatesTypesAtomicallyAndMissingList(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	if err := d.ApplyCatalog(ctx, []CatalogItem{{1, "a"}, {2, "b"}, {3, "c"}}, 1); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := d.GetDetail(ctx, 1); ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if err := d.SaveDetail(ctx, 2, `{"id":2}`, 500, `["fire"]`); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveDetail(ctx, 2, `{"id":2,"v":2}`, 900, `["water"]`); err != nil { // upsert
		t.Fatal(err)
	}
	rec, ok, err := d.GetDetail(ctx, 2)
	if err != nil || !ok || rec.Payload != `{"id":2,"v":2}` || rec.FetchedAt != 900 {
		t.Fatalf("%+v %v %v", rec, ok, err)
	}
	p, ok, err := d.FindPokemon(ctx, 2)
	if err != nil || !ok || p.Types != `["water"]` || !p.Visible {
		t.Fatalf("%+v %v %v", p, ok, err)
	}
	if _, ok, _ := d.FindPokemon(ctx, 99); ok {
		t.Fatal("unknown id found")
	}
	ids, err := d.MissingDetailIDs(ctx)
	if err != nil || len(ids) != 2 || ids[0] != 1 || ids[1] != 3 {
		t.Fatalf("%v %v", ids, err)
	}
	// Unknown pokemon: FK violation, nothing written.
	if err := d.SaveDetail(ctx, 99, `{}`, 1, `[]`); err == nil {
		t.Fatal("expected FK error")
	}
	// Hidden items are not warmed up and report Visible=false.
	if err := d.ApplyCatalog(ctx, []CatalogItem{{1, "a"}}, 2); err != nil {
		t.Fatal(err)
	}
	if p, _, _ := d.FindPokemon(ctx, 3); p.Visible {
		t.Fatal("3 should be hidden")
	}
	if ids, _ := d.MissingDetailIDs(ctx); len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("%v", ids)
	}
}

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
