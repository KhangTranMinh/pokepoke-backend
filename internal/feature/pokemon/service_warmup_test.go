package pokemon

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
)

func TestWarmup_FillsMissingWithBoundedConcurrencyAndSkipsFailures(t *testing.T) {
	e := newEnv(t)
	var items []any
	for i := 1; i <= 30; i++ {
		items = append(items, i, fmt.Sprintf("p%d", i))
	}
	e.cat.set(li(items...), nil)
	if err := e.svc.SyncCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.cat.setDetail(nil, nil, map[int]bool{5: true, 6: true})
	if _, err := e.svc.Detail(t.Context(), 1); err != nil { // already has one
		t.Fatal(err)
	}
	before := e.cat.detailCalls.Load()
	res, err := e.svc.Warmup(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if res.Missing != 29 || res.Fetched != 27 || res.Failed != 2 || res.Aborted {
		t.Fatalf("%+v", res)
	}
	if got := e.cat.detailCalls.Load() - before; got != 29 {
		t.Fatalf("calls %d", got)
	}
	if m := e.cat.maxInFlight.Load(); m > WarmupWorkers {
		t.Fatalf("max concurrency %d > %d", m, WarmupWorkers)
	}
	left, _ := e.db.MissingDetailIDs(t.Context())
	if len(left) != 2 {
		t.Fatalf("still missing %v", left)
	}
	page := decodePage(t, get(e.handler(), "/v1/pokemon?limit=100"))
	if len(page.Items[10].Types) != 2 || len(page.Items[4].Types) != 0 {
		t.Fatalf("types after warmup: %v / %v", page.Items[10].Types, page.Items[4].Types)
	}
}

func TestWarmup_StopsOnCancel(t *testing.T) {
	e := syncedEnv(t)
	gate := make(chan struct{}) // fetches block until ctx is cancelled
	e.cat.setDetail(gate, nil, nil)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, err := e.svc.Warmup(ctx); done <- err }()
	waitFor(t, "workers busy", func() bool { return e.cat.detailCalls.Load() == 3 })
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("warmup did not stop")
	}
	e.svc.WarmupAndLog(ctx) // logs the "stopped" summary path
}

func TestWarmup_AbortsAfterRepeatedFailures(t *testing.T) {
	e := newEnv(t)
	var items []any
	for i := 1; i <= 100; i++ {
		items = append(items, i, fmt.Sprintf("p%d", i))
	}
	e.cat.set(li(items...), nil)
	_ = e.svc.SyncCatalog(t.Context())
	e.cat.setDetail(nil, pokeapi.ErrUpstream, nil)
	res, err := e.svc.Warmup(t.Context())
	if err != nil || !res.Aborted || res.Fetched != 0 || res.Failed >= 100 {
		t.Fatalf("%+v %v", res, err)
	}
	e.svc.WarmupAndLog(t.Context())
}
