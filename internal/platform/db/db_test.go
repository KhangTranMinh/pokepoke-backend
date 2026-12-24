package db

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

func openTest(t *testing.T) *DB {
	t.Helper()
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func openMigrated(t *testing.T) *DB {
	t.Helper()
	d := openTest(t)
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return d
}

func TestOpen_AppliesPragmas(t *testing.T) {
	d := openTest(t)
	tests := []struct {
		pragma, want string
	}{
		{"journal_mode", "wal"},
		{"busy_timeout", "5000"},
		{"foreign_keys", "1"},
		{"synchronous", "1"}, // NORMAL
	}
	for _, tt := range tests {
		t.Run(tt.pragma, func(t *testing.T) {
			var got string
			if err := d.Write.QueryRowContext(t.Context(), "PRAGMA "+tt.pragma).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("write pool PRAGMA %s = %q, want %q", tt.pragma, got, tt.want)
			}
			if err := d.Read.QueryRowContext(t.Context(), "PRAGMA "+tt.pragma).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("read pool PRAGMA %s = %q, want %q", tt.pragma, got, tt.want)
			}
		})
	}
}

func TestOpen_EmptyPathFails(t *testing.T) {
	if _, err := Open(t.Context(), "  "); err == nil {
		t.Fatal("expected error for empty path")
	}
}

func TestOpen_UnopenablePathFails(t *testing.T) {
	_, err := Open(t.Context(), filepath.Join(t.TempDir(), "missing-dir", "x.db"))
	if err == nil || !strings.Contains(err.Error(), "connect write pool") {
		t.Fatalf("err = %v, want connect write pool error", err)
	}
}

func TestOpen_PoolSizes(t *testing.T) {
	d := openTest(t)
	if got := d.Write.Stats().MaxOpenConnections; got != 1 {
		t.Errorf("write pool max conns = %d, want 1", got)
	}
	if got := d.Read.Stats().MaxOpenConnections; got != readPoolMax {
		t.Errorf("read pool max conns = %d, want %d", got, readPoolMax)
	}
}

func TestReadPool_RejectsWrites(t *testing.T) {
	d := openMigrated(t)
	err := d.ReadQ.SetSyncState(t.Context(), sqlc.SetSyncStateParams{Key: "k", Value: "v", UpdatedAt: 1})
	if err == nil {
		t.Fatal("write through the read pool succeeded, want error")
	}
}

func TestMigrate_EmptyDBThenRerunIsNoop(t *testing.T) {
	d := openTest(t)
	ctx := t.Context()
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}

	for _, table := range []string{"pokemon", "pokemon_detail", "sync_state"} {
		var n int
		if err := d.Read.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&n); err != nil || n != 1 {
			t.Errorf("table %s: count=%d err=%v, want 1", table, n, err)
		}
	}
	var applied int
	if err := d.Read.QueryRowContext(ctx, "SELECT COUNT(*) FROM goose_db_version WHERE version_id = 1").Scan(&applied); err != nil || applied != 1 {
		t.Errorf("migration 1 recorded %d times (err=%v), want 1", applied, err)
	}
}

func TestMigrate_ReopenExistingDB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "again.db")
	for i := range 2 {
		d, err := Open(t.Context(), path)
		if err != nil {
			t.Fatalf("open #%d: %v", i, err)
		}
		if err := d.Migrate(t.Context()); err != nil {
			t.Fatalf("migrate #%d: %v", i, err)
		}
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrate_ClosedDBFails(t *testing.T) {
	d := openTest(t)
	_ = d.Close()
	if err := d.Migrate(t.Context()); err == nil {
		t.Fatal("expected error on closed DB")
	}
}

func TestSchema_ImageStatusCheckAndCascade(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	if _, err := d.Write.ExecContext(ctx, "INSERT INTO pokemon (id, name, position, image_status, updated_at) VALUES (1, 'a', 1, 'bogus', 0)"); err == nil {
		t.Error("invalid image_status accepted, want CHECK failure")
	}
	if _, err := d.Write.ExecContext(ctx, "INSERT INTO pokemon_detail (pokemon_id, payload, fetched_at) VALUES (99, '{}', 0)"); err == nil {
		t.Error("detail for unknown pokemon accepted, want foreign key failure")
	}
	if err := d.WriteQ.UpsertPokemon(ctx, sqlc.UpsertPokemonParams{ID: 1, Name: "bulbasaur", Position: 1, UpdatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, "INSERT INTO pokemon_detail (pokemon_id, payload, fetched_at) VALUES (1, '{}', 0)"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, "DELETE FROM pokemon WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.Read.QueryRowContext(ctx, "SELECT COUNT(*) FROM pokemon_detail").Scan(&n); err != nil || n != 0 {
		t.Errorf("detail rows after cascade = %d (err=%v), want 0", n, err)
	}
}

func TestCatalogSynced_FalseUntilSyncStateRowExists(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()

	synced, err := d.CatalogSynced(ctx)
	if err != nil || synced {
		t.Fatalf("before sync: synced=%v err=%v, want false, nil", synced, err)
	}
	if err := d.WriteQ.SetSyncState(ctx, sqlc.SetSyncStateParams{Key: CatalogSyncedKey, Value: "1", UpdatedAt: 5}); err != nil {
		t.Fatal(err)
	}
	synced, err = d.CatalogSynced(ctx)
	if err != nil || !synced {
		t.Fatalf("after sync: synced=%v err=%v, want true, nil", synced, err)
	}
}

func TestCatalogSynced_UnreachableDBReturnsError(t *testing.T) {
	d := openMigrated(t)
	_ = d.Close()
	if _, err := d.CatalogSynced(t.Context()); err == nil {
		t.Fatal("expected error when the DB is closed")
	}
}

func TestSetSyncState_UpsertOverwrites(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	for i, v := range []string{"a", "b"} {
		if err := d.WriteQ.SetSyncState(ctx, sqlc.SetSyncStateParams{Key: "k", Value: v, UpdatedAt: int64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	row, err := d.ReadQ.GetSyncState(ctx, "k")
	if err != nil || row.Value != "b" || row.UpdatedAt != 1 {
		t.Fatalf("row = %+v err=%v, want value b updatedAt 1", row, err)
	}
}

func TestConcurrentWrites_NeverHitSQLiteBusy(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()

	const goroutines, perGoroutine = 32, 25
	var wg sync.WaitGroup
	errs := make(chan error, goroutines*perGoroutine)
	for g := range goroutines {
		wg.Go(func() {
			for i := range perGoroutine {
				id := int64(g*perGoroutine + i + 1)
				err := d.WriteQ.UpsertPokemon(ctx, sqlc.UpsertPokemonParams{
					ID: id, Name: fmt.Sprintf("p%d", id), Position: id, UpdatedAt: id,
				})
				if err != nil {
					errs <- err
					return
				}
				// Readers run concurrently with the writers.
				if _, err := d.ReadQ.CountPokemon(ctx); err != nil {
					errs <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent access failed: %v", err)
	}

	n, err := d.ReadQ.CountPokemon(ctx)
	if err != nil || n != goroutines*perGoroutine {
		t.Fatalf("rows = %d (err=%v), want %d", n, err, goroutines*perGoroutine)
	}
}
