package pokemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
)

// FetchDetail makes fakeCatalog a full Upstream. Behaviour is scripted through
// fields set before the test starts the service (or under mu).
func (f *fakeCatalog) FetchDetail(ctx context.Context, id int) (pokeapi.Detail, error) {
	f.detailCalls.Add(1)
	cur := f.inFlight.Add(1)
	defer f.inFlight.Add(-1)
	for {
		m := f.maxInFlight.Load()
		if cur <= m || f.maxInFlight.CompareAndSwap(m, cur) {
			break
		}
	}
	f.mu.Lock()
	gate, derr, failIDs := f.gate, f.detailErr, f.failIDs
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return pokeapi.Detail{}, ctx.Err()
		}
	}
	if derr != nil {
		return pokeapi.Detail{}, derr
	}
	if failIDs[id] {
		return pokeapi.Detail{}, pokeapi.ErrUpstream
	}
	return sampleDetail(id), nil
}

func (f *fakeCatalog) setDetail(gate chan struct{}, err error, failIDs map[int]bool) {
	f.mu.Lock()
	f.gate, f.detailErr, f.failIDs = gate, err, failIDs
	f.mu.Unlock()
}

// sampleDetail: id 1 is the root of a chain 1 -> 2 -> 3; other ids are lone.
func sampleDetail(id int) pokeapi.Detail {
	d := pokeapi.Detail{
		ID: id, Name: fmt.Sprintf("p%d", id), HeightDecimeters: 7, WeightHectograms: 69, BaseExperience: 64,
		Types:     []string{"grass", "poison"},
		Abilities: []pokeapi.DetailAbil{{Name: "overgrow"}},
		Stats:     []pokeapi.DetailStat{{Name: "hp", BaseValue: 45}},
	}
	lvl := 16
	switch id {
	case 1:
		d.EvolutionChain = pokeapi.EvolutionNode{
			Pokemon: pokeapi.EvolutionPokemon{ID: 1, Name: "p1"},
			EvolvesTo: []pokeapi.EvolutionNode{{
				Pokemon:   pokeapi.EvolutionPokemon{ID: 2, Name: "p2"},
				Condition: &pokeapi.Condition{Trigger: "level-up", MinLevel: &lvl},
				EvolvesTo: []pokeapi.EvolutionNode{{
					Pokemon:   pokeapi.EvolutionPokemon{ID: 999, Name: "ghost"},
					Condition: &pokeapi.Condition{Trigger: "level-up"},
				}},
			}},
		}
	default:
		d.EvolutionChain = pokeapi.EvolutionNode{Pokemon: pokeapi.EvolutionPokemon{ID: id, Name: d.Name}}
	}
	return d
}

func syncedEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.cat.set(li(1, "p1", 2, "p2", 3, "p3"), nil)
	if err := e.svc.SyncCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	return e
}

func decodeDetail(t *testing.T, body string) DetailView {
	t.Helper()
	var v DetailView
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return v
}

func TestDetail_MissingFetchesStoresAndBuildsResponse(t *testing.T) {
	e := syncedEnv(t)
	rec := get(e.handler(), "/v1/pokemon/1")
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=300" {
		t.Fatalf("Cache-Control %q", got)
	}
	v := decodeDetail(t, rec.Body.String())
	if v.ID != 1 || v.Name != "p1" || v.ImageURL != imgBase+"/placeholder.png" || v.ThumbnailURL != v.ImageURL {
		t.Fatalf("bad head: %+v", v)
	}
	if want := "2023-11-14T22:13:20Z"; v.FetchedAt != want { // fake clock 1_700_000_000_000 ms
		t.Fatalf("fetchedAt %q want %q", v.FetchedAt, want)
	}
	if strings.HasPrefix(v.FetchedAt, "0001") {
		t.Fatal("zero fetchedAt")
	}
	chain := v.EvolutionChain
	if chain.Condition != nil || chain.Pokemon.ID != 1 || len(chain.Pokemon.Types) != 2 {
		t.Fatalf("root: %+v", chain)
	}
	n2 := chain.EvolvesTo[0]
	// p2 has no detail yet: types [] from the table, but the node is present.
	if n2.Pokemon.ID != 2 || n2.Pokemon.Types == nil || n2.Condition == nil || *n2.Condition.MinLevel != 16 {
		t.Fatalf("node 2: %+v", n2)
	}
	ghost := n2.EvolvesTo[0]
	if ghost.Pokemon.ID != 999 || ghost.Pokemon.Name != "ghost" || ghost.Pokemon.ImageURL != imgBase+"/placeholder.png" || len(ghost.Pokemon.Types) != 0 || ghost.EvolvesTo == nil {
		t.Fatalf("absent node: %+v", ghost)
	}
	// pokemon.types updated: the list shows them.
	page := decodePage(t, get(e.handler(), "/v1/pokemon"))
	if got := page.Items[0].Types; len(got) != 2 || got[0] != "grass" {
		t.Fatalf("list types: %v", got)
	}
	if len(page.Items[1].Types) != 0 {
		t.Fatalf("p2 types should still be empty: %v", page.Items[1].Types)
	}
}

func TestDetail_CachedImagesInEvolutionNodes(t *testing.T) {
	e := syncedEnv(t)
	if _, err := e.db.Write.Exec(`UPDATE pokemon SET image_status='cached' WHERE id IN (1,2)`); err != nil {
		t.Fatal(err)
	}
	v, err := e.svc.Detail(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if v.ImageURL != imgBase+"/artwork/1.png" || v.ThumbnailURL != imgBase+"/thumb/1.png" {
		t.Fatalf("%+v", v)
	}
	if n := v.EvolutionChain.EvolvesTo[0].Pokemon; n.ImageURL != imgBase+"/artwork/2.png" {
		t.Fatalf("node: %+v", n)
	}
}

func TestDetail_FreshDoesNotCallPokeAPI(t *testing.T) {
	e := syncedEnv(t)
	for range 3 {
		if rec := get(e.handler(), "/v1/pokemon/2"); rec.Code != 200 {
			t.Fatal(rec.Body)
		}
	}
	if n := e.cat.detailCalls.Load(); n != 1 {
		t.Fatalf("FetchDetail calls %d, want 1", n)
	}
	e.clk.Advance(DetailTTL - time.Hour)
	get(e.handler(), "/v1/pokemon/2")
	if n := e.cat.detailCalls.Load(); n != 1 {
		t.Fatalf("still fresh, calls %d", n)
	}
}

func TestDetail_ConcurrentRequestsShareOneFetch(t *testing.T) {
	e := syncedEnv(t)
	gate := make(chan struct{})
	e.cat.setDetail(gate, nil, nil)
	var wg sync.WaitGroup
	codes := make([]int, 10)
	for i := range codes {
		wg.Add(1)
		go func() { defer wg.Done(); codes[i] = get(e.handler(), "/v1/pokemon/3").Code }()
	}
	waitFor(t, "fetch started", func() bool { return e.cat.detailCalls.Load() >= 1 })
	time.Sleep(50 * time.Millisecond) // let the other requests join the flight
	close(gate)
	wg.Wait()
	for _, c := range codes {
		if c != 200 {
			t.Fatalf("codes %v", codes)
		}
	}
	if n := e.cat.detailCalls.Load(); n != 1 {
		t.Fatalf("FetchDetail calls %d, want 1", n)
	}
}

func TestDetail_StaleServesOldAndRefreshesInBackground(t *testing.T) {
	e := syncedEnv(t)
	first, err := e.svc.Detail(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(DetailTTL + time.Hour)
	v, err := e.svc.Detail(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if v.FetchedAt != first.FetchedAt {
		t.Fatalf("stale request must serve the old copy: %s vs %s", v.FetchedAt, first.FetchedAt)
	}
	waitFor(t, "background refresh", func() bool { return e.cat.detailCalls.Load() == 2 })
	waitFor(t, "refreshed copy stored", func() bool {
		r, _, _ := e.db.GetDetail(t.Context(), 2)
		return r.FetchedAt == e.clk.Now().UnixMilli()
	})
	again, _ := e.svc.Detail(t.Context(), 2)
	if again.FetchedAt == first.FetchedAt {
		t.Fatal("fetchedAt not updated after refresh")
	}
}

func TestDetail_StaleRefreshFailureKeepsCopyAndBacksOff(t *testing.T) {
	e := syncedEnv(t)
	if _, err := e.svc.Detail(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(DetailTTL + time.Hour)
	e.cat.setDetail(nil, pokeapi.ErrUpstream, nil)
	for range 3 {
		if _, err := e.svc.Detail(t.Context(), 2); err != nil {
			t.Fatalf("stored copy must be served: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitFor(t, "failed refresh", func() bool { return e.cat.detailCalls.Load() >= 2 })
	time.Sleep(50 * time.Millisecond)
	if n := e.cat.detailCalls.Load(); n != 2 {
		t.Fatalf("calls %d: a failed refresh must back off, not retry per request", n)
	}
	e.clk.Advance(refreshRetryAfter + time.Second)
	e.cat.setDetail(nil, nil, nil)
	_, _ = e.svc.Detail(t.Context(), 2)
	waitFor(t, "retry after backoff", func() bool { return e.cat.detailCalls.Load() == 3 })
}

func TestDetail_UpstreamErrorWithoutCopyIs502(t *testing.T) {
	e := syncedEnv(t)
	e.cat.setDetail(nil, pokeapi.ErrUpstream, nil)
	rec := get(e.handler(), "/v1/pokemon/1")
	if rec.Code != 502 || !strings.Contains(rec.Body.String(), `"upstream_unavailable"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("ETag") != "" {
		t.Fatal("errors must not carry cache headers")
	}
}

func TestDetail_ErrorMapping(t *testing.T) {
	e := syncedEnv(t)
	h := e.handler()
	for _, tc := range []struct {
		path string
		code int
		body string
	}{
		{"/v1/pokemon/0", 400, "invalid_parameter"},
		{"/v1/pokemon/-1", 400, "invalid_parameter"},
		{"/v1/pokemon/abc", 400, "invalid_parameter"},
		{"/v1/pokemon/%2B5", 400, "invalid_parameter"},
		{"/v1/pokemon/99999999999999999999", 400, "invalid_parameter"},
		{"/v1/pokemon/424242", 404, "pokemon_not_found"},
	} {
		rec := get(h, tc.path)
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.body) {
			t.Errorf("%s: %d %s", tc.path, rec.Code, rec.Body)
		}
	}
	if n := e.cat.detailCalls.Load(); n != 0 {
		t.Fatalf("unknown ids must not reach PokeAPI, calls %d", n)
	}
}

func TestDetail_UpstreamNotFoundIs404(t *testing.T) {
	e := syncedEnv(t)
	e.cat.setDetail(nil, pokeapi.ErrNotFound, nil)
	if rec := get(e.handler(), "/v1/pokemon/1"); rec.Code != 404 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestDetail_HiddenAndBeforeSync(t *testing.T) {
	e := newEnv(t)
	if rec := get(e.handler(), "/v1/pokemon/1"); rec.Code != 503 {
		t.Fatalf("before sync: %d", rec.Code)
	}
	e.cat.set(li(1, "p1", 2, "p2"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	e.cat.set(li(2, "p2"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	if rec := get(e.handler(), "/v1/pokemon/1"); rec.Code != 404 {
		t.Fatalf("hidden: %d", rec.Code)
	}
}

func TestDetail_ETagAndIfNoneMatch(t *testing.T) {
	e := syncedEnv(t)
	h := e.handler()
	rec := get(h, "/v1/pokemon/1")
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no etag")
	}
	rec = get(h, "/v1/pokemon/1", "If-None-Match", etag)
	if rec.Code != 304 || rec.Body.Len() != 0 || rec.Header().Get("Cache-Control") == "" {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
	if rec := get(h, "/v1/pokemon/2", "If-None-Match", etag); rec.Code != 200 {
		t.Fatalf("etag of another id matched: %d", rec.Code)
	}
}

func TestDetail_CallerCancelDoesNotAbortSharedFetch(t *testing.T) {
	e := syncedEnv(t)
	gate := make(chan struct{})
	e.cat.setDetail(gate, nil, nil)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, err := e.svc.Detail(ctx, 3); done <- err }()
	waitFor(t, "fetch started", func() bool { return e.cat.detailCalls.Load() == 1 })
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	close(gate)
	waitFor(t, "detail stored anyway", func() bool {
		_, ok, _ := e.db.GetDetail(t.Context(), 3)
		return ok
	})
}

func TestClose_StopsInFlightFetchAndRejectsNewWork(t *testing.T) {
	e := syncedEnv(t)
	e.cat.setDetail(make(chan struct{}), nil, nil) // never opened
	done := make(chan error, 1)
	go func() { _, err := e.svc.Detail(t.Context(), 3); done <- err }()
	waitFor(t, "fetch started", func() bool { return e.cat.detailCalls.Load() == 1 })
	e.svc.Close()
	if err := <-done; err == nil {
		t.Fatal("fetch should fail after Close")
	}
	if _, err := e.svc.Detail(t.Context(), 2); err == nil {
		t.Fatal("new fetch after Close should fail")
	}
	e.svc.Close() // idempotent
}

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

type fakeWarmer struct{ calls atomic.Int32 }

func (w *fakeWarmer) WarmupAndLog(context.Context) { w.calls.Add(1) }

func TestJob_WarmsUpAfterSyncAndAtStartupWhenFresh(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "p1"), nil)
	w := &fakeWarmer{}
	j := newJob(e, time.Hour, time.Millisecond)
	j.Warmer = w
	stop := runJob(t, j)
	waitFor(t, "warmup after sync", func() bool { return w.calls.Load() == 1 })
	stop()

	// Catalog now fresh: a restart warms up without syncing.
	w2 := &fakeWarmer{}
	j2 := newJob(e, time.Hour, time.Millisecond)
	j2.Warmer = w2
	stop2 := runJob(t, j2)
	waitFor(t, "startup warmup", func() bool { return w2.calls.Load() == 1 })
	stop2()
	if n := e.cat.calls.Load(); n != 1 {
		t.Fatalf("catalog syncs %d", n)
	}
}

func TestAllImageURLsStartWithPublicBaseURL(t *testing.T) {
	e := syncedEnv(t)
	if _, err := e.db.Write.Exec(`UPDATE pokemon SET image_status='cached' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Write.Exec(`UPDATE pokemon SET image_status='missing' WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	var urls []string
	for _, it := range decodePage(t, get(e.handler(), "/v1/pokemon")).Items {
		urls = append(urls, it.ImageURL, it.ThumbnailURL)
	}
	v, _ := e.svc.Detail(t.Context(), 1)
	urls = append(urls, v.ImageURL, v.ThumbnailURL)
	var walk func(n EvolutionView)
	walk = func(n EvolutionView) {
		urls = append(urls, n.Pokemon.ImageURL, n.Pokemon.ThumbnailURL)
		for _, c := range n.EvolvesTo {
			walk(c)
		}
	}
	walk(v.EvolutionChain)
	for _, u := range urls {
		if !strings.HasPrefix(u, imgBase+"/") {
			t.Errorf("url %q does not start with %s/", u, imgBase)
		}
	}
	if urls[0] != imgBase+"/artwork/1.png" || urls[2] != imgBase+"/placeholder.png" {
		t.Errorf("unexpected urls: %v", urls[:4])
	}
}
