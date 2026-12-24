package db

import (
	"context"
	"reflect"
	"testing"
)

func names(t *testing.T, d *DB, offset, limit int) []string {
	t.Helper()
	rows, _, err := d.ListVisible(t.Context(), offset, limit)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, r := range rows {
		out = append(out, r.Name)
	}
	return out
}

func TestApplyCatalog_IdempotentAndKeepsTypesAndImageStatus(t *testing.T) {
	d := openMigrated(t)
	items := []CatalogItem{{1, "bulbasaur"}, {2, "ivysaur"}, {10001, "deoxys-attack"}}
	if err := d.ApplyCatalog(t.Context(), items, 1000); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(t.Context(), `UPDATE pokemon SET types='["grass"]', image_status='cached' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if err := d.ApplyCatalog(t.Context(), items, 2000); err != nil {
		t.Fatal(err)
	}

	rows, total, err := d.ListVisible(t.Context(), 0, 10)
	if err != nil || total != 3 || len(rows) != 3 {
		t.Fatalf("rows=%v total=%d err=%v", rows, total, err)
	}
	if rows[0].Types != `["grass"]` || rows[0].ImageStatus != "cached" || rows[1].ImageStatus != "pending" || rows[1].Types != "[]" {
		t.Errorf("types / image_status changed by sync: %+v", rows)
	}
	if got := names(t, d, 0, 10); !reflect.DeepEqual(got, []string{"bulbasaur", "ivysaur", "deoxys-attack"}) {
		t.Errorf("order = %v", got)
	}
	ms, ok, err := d.CatalogSyncedAt(t.Context())
	if err != nil || !ok || ms != 2000 {
		t.Errorf("CatalogSyncedAt = %d %v %v", ms, ok, err)
	}
}

func TestApplyCatalog_VanishedItemIsHiddenNotDeletedAndComesBack(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	if err := d.ApplyCatalog(ctx, []CatalogItem{{1, "a"}, {2, "b"}, {3, "c"}}, 1); err != nil {
		t.Fatal(err)
	}
	if err := d.ApplyCatalog(ctx, []CatalogItem{{1, "a"}, {3, "c"}}, 2); err != nil {
		t.Fatal(err)
	}
	if got := names(t, d, 0, 10); !reflect.DeepEqual(got, []string{"a", "c"}) {
		t.Errorf("visible = %v", got)
	}
	var pos int64
	if err := d.Read.QueryRowContext(ctx, `SELECT position FROM pokemon WHERE id=2`).Scan(&pos); err != nil || pos != -2 {
		t.Errorf("vanished position = %d (err %v), want -2", pos, err)
	}
	if err := d.ApplyCatalog(ctx, []CatalogItem{{2, "b"}, {1, "a"}, {3, "c"}}, 3); err != nil {
		t.Fatal(err)
	}
	if got := names(t, d, 0, 10); !reflect.DeepEqual(got, []string{"b", "a", "c"}) {
		t.Errorf("after return = %v", got)
	}
}

func TestApplyCatalog_ReorderDoesNotViolateUniquePosition(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	if err := d.ApplyCatalog(ctx, []CatalogItem{{1, "a"}, {2, "b"}, {3, "c"}, {4, "d"}}, 1); err != nil {
		t.Fatal(err)
	}
	// Swap, rotate, drop one and insert a new one in front.
	if err := d.ApplyCatalog(ctx, []CatalogItem{{9, "z"}, {3, "c"}, {1, "a"}, {2, "b"}}, 2); err != nil {
		t.Fatalf("reorder: %v", err)
	}
	if got := names(t, d, 0, 10); !reflect.DeepEqual(got, []string{"z", "c", "a", "b"}) {
		t.Errorf("order = %v", got)
	}
}

func TestApplyCatalog_DuplicateIDKeepsFirstAndFailureRollsBack(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	if err := d.ApplyCatalog(ctx, []CatalogItem{{1, "a"}, {1, "a"}, {2, "b"}}, 1); err != nil {
		t.Fatal(err)
	}
	if got := names(t, d, 0, 10); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("order = %v", got)
	}
	// Duplicate name on another id violates UNIQUE(name): nothing may change.
	if err := d.ApplyCatalog(ctx, []CatalogItem{{2, "b"}, {1, "a"}, {3, "a"}}, 5); err == nil {
		t.Fatal("expected unique violation")
	}
	if got := names(t, d, 0, 10); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("not rolled back: %v", got)
	}
	if ms, _, _ := d.CatalogSyncedAt(ctx); ms != 1 {
		t.Errorf("sync time changed to %d", ms)
	}
}

func TestListVisible_PaginationAndOffsetBeyondTotal(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	var items []CatalogItem
	for i := int64(1); i <= 5; i++ {
		items = append(items, CatalogItem{ID: 100 - i, Name: string(rune('a' + i))})
	}
	if err := d.ApplyCatalog(ctx, items, 1); err != nil {
		t.Fatal(err)
	}
	if got := names(t, d, 1, 2); !reflect.DeepEqual(got, []string{"c", "d"}) {
		t.Errorf("page = %v", got)
	}
	rows, total, err := d.ListVisible(ctx, 5, 10)
	if err != nil || total != 5 || len(rows) != 0 {
		t.Errorf("beyond total: rows=%v total=%d err=%v", rows, total, err)
	}
}

func TestCatalogQueries_ClosedDBFailsAndSyncedAtEmpty(t *testing.T) {
	d := openMigrated(t)
	if _, ok, err := d.CatalogSyncedAt(t.Context()); ok || err != nil {
		t.Errorf("fresh: ok=%v err=%v", ok, err)
	}
	if _, err := d.Write.ExecContext(t.Context(), `INSERT INTO sync_state(key,value,updated_at) VALUES('catalog_synced_at','oops',1)`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.CatalogSyncedAt(t.Context()); err == nil {
		t.Error("expected parse error")
	}
	_ = d.Close()
	ctx := context.Background()
	if err := d.ApplyCatalog(ctx, nil, 1); err == nil {
		t.Error("ApplyCatalog on closed DB should fail")
	}
	if _, _, err := d.ListVisible(ctx, 0, 1); err == nil {
		t.Error("ListVisible on closed DB should fail")
	}
	if _, _, err := d.CatalogSyncedAt(ctx); err == nil {
		t.Error("CatalogSyncedAt on closed DB should fail")
	}
}
