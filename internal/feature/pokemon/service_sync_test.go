package pokemon

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
)

func TestSyncCatalog_StoresItemsAndWritesSyncTimeFromClock(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "bulbasaur", 2, "ivysaur"), nil)
	if err := e.svc.SyncCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SyncCatalog(t.Context()); err != nil { // idempotent
		t.Fatal(err)
	}
	ms, ok, err := e.db.CatalogSyncedAt(t.Context())
	if err != nil || !ok || ms != 1_700_000_000_000 {
		t.Fatalf("synced at = %d %v %v", ms, ok, err)
	}
	p, err := e.svc.List(t.Context(), 0, 10)
	if err != nil || p.Total != 2 || len(p.Items) != 2 {
		t.Fatalf("page=%+v err=%v", p, err)
	}
}

func TestSyncCatalog_FailuresKeepOldCatalog(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "a"), nil)
	if err := e.svc.SyncCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.cat.set(nil, pokeapi.ErrUpstream)
	if err := e.svc.SyncCatalog(t.Context()); !errors.Is(err, pokeapi.ErrUpstream) {
		t.Errorf("err = %v", err)
	}
	e.cat.set(nil, nil) // an empty answer must not hide everything
	if err := e.svc.SyncCatalog(t.Context()); err == nil {
		t.Error("empty catalog accepted")
	}
	if p, _ := e.svc.List(t.Context(), 0, 10); p.Total != 1 {
		t.Errorf("total = %d, want 1", p.Total)
	}
}

func TestSyncCatalog_VanishedItemIsHiddenFromList(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "a", 2, "b", 3, "c"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	e.cat.set(li(3, "c", 1, "a"), nil) // b vanished, a / c reordered
	if err := e.svc.SyncCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	p, _ := e.svc.List(t.Context(), 0, 10)
	if p.Total != 2 || p.Items[0].Name != "c" || p.Items[1].Name != "a" {
		t.Errorf("page = %+v", p)
	}
}

func TestCatalogDue(t *testing.T) {
	e := newEnv(t)
	due, err := e.svc.CatalogDue(t.Context(), 24*time.Hour)
	if err != nil || !due {
		t.Fatalf("never synced: due=%v err=%v", due, err)
	}
	e.cat.set(li(1, "a"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	if due, _ := e.svc.CatalogDue(t.Context(), 24*time.Hour); due {
		t.Error("fresh catalog reported due")
	}
	e.clk.Advance(25 * time.Hour)
	if due, _ := e.svc.CatalogDue(t.Context(), 24*time.Hour); !due {
		t.Error("old catalog not due")
	}
	_ = e.db.Close()
	if _, err := e.svc.CatalogDue(context.Background(), time.Hour); err == nil {
		t.Error("closed DB should error")
	}
}

func TestReady_Flips503To200AfterFirstSync(t *testing.T) {
	e := newEnv(t)
	h := e.handler()
	if rec := get(h, "/health/ready"); rec.Code != 503 {
		t.Fatalf("before sync: %d", rec.Code)
	}
	e.cat.set(li(1, "a"), nil)
	if err := e.svc.SyncCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rec := get(h, "/health/ready"); rec.Code != 200 {
		t.Fatalf("after sync: %d", rec.Code)
	}
}
