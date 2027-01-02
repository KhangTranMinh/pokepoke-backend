package pokemon

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

const imgBase = "https://pokepoke-dev.duckdns.org/images"

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// fakeCatalog returns a scripted list (or error) and counts calls.
type fakeCatalog struct {
	mu    sync.Mutex
	items []pokeapi.ListItem
	err   error
	calls atomic.Int32

	// FetchDetail scripting (see detail_test.go).
	detailCalls atomic.Int32
	inFlight    atomic.Int32
	maxInFlight atomic.Int32
	gate        chan struct{}
	detailErr   error
	failIDs     map[int]bool
}

func (f *fakeCatalog) ListPokemon(context.Context) ([]pokeapi.ListItem, error) {
	f.calls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.items, f.err
}

func (f *fakeCatalog) set(items []pokeapi.ListItem, err error) {
	f.mu.Lock()
	f.items, f.err = items, err
	f.mu.Unlock()
}

func li(pairs ...any) []pokeapi.ListItem {
	var out []pokeapi.ListItem
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, pokeapi.ListItem{ID: pairs[i].(int), Name: pairs[i+1].(string)})
	}
	return out
}

type env struct {
	db  *db.DB
	cat *fakeCatalog
	clk *fakeClock
	svc *Service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	e := &env{db: d, cat: &fakeCatalog{}, clk: &fakeClock{t: time.UnixMilli(1_700_000_000_000)}}
	e.svc = NewService(d, e.cat, e.clk, imgBase+"/", quiet)
	t.Cleanup(e.svc.Close)
	return e
}

func (e *env) handler() http.Handler {
	return server.NewHandler(quiet, e.db, NewHandler(e.svc, quiet).Register)
}

func get(h http.Handler, target string, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for i := 0; i < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

type failingLister struct{ err error }

func (f failingLister) List(context.Context, int, int) (ListPage, error) { return ListPage{}, f.err }
func (f failingLister) Search(context.Context, string, int) (SearchResult, error) {
	return SearchResult{}, f.err
}
func (f failingLister) Detail(context.Context, int64) (DetailResult, error) {
	return DetailResult{}, f.err
}

// --- Job ---

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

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
