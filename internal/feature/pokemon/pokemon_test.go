package pokemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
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

func decodePage(t *testing.T, rec *httptest.ResponseRecorder) ListPage {
	t.Helper()
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var p ListPage
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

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

func TestList_ImageURLsPointToServerAndTypesAreArrays(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "bulbasaur", 2, "ivysaur", 3, "venusaur", 4, "charmander"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	for _, q := range []string{
		`UPDATE pokemon SET types='["grass","poison"]', image_status='cached' WHERE id=1`,
		`UPDATE pokemon SET image_status='missing' WHERE id=2`,
		`UPDATE pokemon SET types='garbage' WHERE id=3`,
	} {
		if _, err := e.db.Write.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	rec := get(e.handler(), "/v1/pokemon?limit=10")
	p := decodePage(t, rec)
	want := []Item{
		{1, "bulbasaur", imgBase + "/artwork/1.png", imgBase + "/thumb/1.png", []string{"grass", "poison"}},
		{2, "ivysaur", imgBase + "/placeholder.png", imgBase + "/placeholder.png", []string{}},
		{3, "venusaur", imgBase + "/placeholder.png", imgBase + "/placeholder.png", []string{}},
		{4, "charmander", imgBase + "/placeholder.png", imgBase + "/placeholder.png", []string{}},
	}
	for i, w := range want {
		g := p.Items[i]
		if g.ID != w.ID || g.ImageURL != w.ImageURL || g.ThumbnailURL != w.ThumbnailURL || strings.Join(g.Types, ",") != strings.Join(w.Types, ",") {
			t.Errorf("item %d = %+v, want %+v", i, g, w)
		}
	}
	if !strings.Contains(rec.Body.String(), `"types":[]`) || strings.Contains(rec.Body.String(), "null") {
		t.Errorf("body has null / missing empty array: %s", rec.Body)
	}
}

func TestListHandler_PaginationDefaultsAndOffsetBeyondTotal(t *testing.T) {
	e := newEnv(t)
	var items []pokeapi.ListItem
	for i := 1; i <= 30; i++ {
		items = append(items, pokeapi.ListItem{ID: i, Name: "p" + string(rune('a'+i%26)) + string(rune('a'+i/26))})
	}
	e.cat.set(items, nil)
	_ = e.svc.SyncCatalog(t.Context())
	h := e.handler()

	p := decodePage(t, get(h, "/v1/pokemon"))
	if p.Offset != 0 || p.Limit != 20 || p.Total != 30 || len(p.Items) != 20 || p.Items[0].ID != 1 {
		t.Errorf("default page = %+v", p)
	}
	p = decodePage(t, get(h, "/v1/pokemon?offset=20&limit=20"))
	if len(p.Items) != 10 || p.Items[0].ID != 21 || p.Offset != 20 {
		t.Errorf("second page = %+v", p)
	}
	rec := get(h, "/v1/pokemon?offset=30&limit=5")
	p = decodePage(t, rec)
	if p.Total != 30 || len(p.Items) != 0 || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Errorf("offset >= total: %s", rec.Body)
	}
	if p = decodePage(t, get(h, "/v1/pokemon?limit=100")); len(p.Items) != 30 {
		t.Errorf("limit=100: %d items", len(p.Items))
	}
}

func TestListHandler_InvalidParametersReturn400(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "a"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	h := e.handler()
	for _, q := range []string{"limit=0", "limit=101", "limit=-1", "limit=abc", "limit=", "offset=-1", "offset=x", "offset=", "offset=1.5"} {
		t.Run(q, func(t *testing.T) {
			rec := get(h, "/v1/pokemon?"+q)
			var body struct {
				Error struct{ Code, RequestID string }
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &body)
			if rec.Code != 400 || body.Error.Code != "invalid_parameter" || body.Error.RequestID == "" {
				t.Errorf("status=%d body=%s", rec.Code, rec.Body)
			}
			if rec.Header().Get("Cache-Control") != "" {
				t.Error("errors must not carry Cache-Control")
			}
		})
	}
}

func TestListHandler_ETagAndIfNoneMatchReturn304(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "a", 2, "b"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	h := e.handler()

	rec := get(h, "/v1/pokemon?limit=2")
	etag := rec.Header().Get("ETag")
	if rec.Code != 200 || etag == "" || rec.Header().Get("Cache-Control") != "public, max-age=300" {
		t.Fatalf("status=%d etag=%q cc=%q", rec.Code, etag, rec.Header().Get("Cache-Control"))
	}
	for _, inm := range []string{etag, "W/" + etag, `"zzz", ` + etag, "*"} {
		r := get(h, "/v1/pokemon?limit=2", "If-None-Match", inm)
		if r.Code != 304 || r.Body.Len() != 0 || r.Header().Get("ETag") != etag || r.Header().Get("Cache-Control") == "" {
			t.Errorf("If-None-Match %q: status=%d body=%q", inm, r.Code, r.Body)
		}
	}
	if r := get(h, "/v1/pokemon?limit=2", "If-None-Match", `"other"`); r.Code != 200 {
		t.Errorf("mismatch status = %d", r.Code)
	}
	if r := get(h, "/v1/pokemon?limit=1"); r.Header().Get("ETag") == etag {
		t.Error("different page must have a different ETag")
	}

	// Catalog content changes -> ETag changes -> old validator gets 200.
	e.cat.set(li(1, "a", 2, "b2"), nil)
	if err := e.svc.SyncCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	r := get(h, "/v1/pokemon?limit=2", "If-None-Match", etag)
	if r.Code != 200 || r.Header().Get("ETag") == etag {
		t.Errorf("after change: status=%d etag=%q", r.Code, r.Header().Get("ETag"))
	}
}

func TestListHandler_BeforeFirstSyncReturns503NotReady(t *testing.T) {
	e := newEnv(t)
	rec := get(e.handler(), "/v1/pokemon")
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "not_ready") || rec.Header().Get("Cache-Control") != "" {
		t.Errorf("status=%d body=%s", rec.Code, rec.Body)
	}
}

func TestListHandler_StoreErrorReturns500WithoutDetails(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "a"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	_ = e.db.Close()
	rec := get(e.handler(), "/v1/pokemon")
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "internal_error") || strings.Contains(rec.Body.String(), "sql") {
		t.Errorf("status=%d body=%s", rec.Code, rec.Body)
	}
}

type failingLister struct{ err error }

func (f failingLister) List(context.Context, int, int) (ListPage, error) { return ListPage{}, f.err }
func (f failingLister) Search(context.Context, string, int) (SearchResult, error) {
	return SearchResult{}, f.err
}
func (f failingLister) Detail(context.Context, int64) (DetailView, error) {
	return DetailView{}, f.err
}

func TestListHandler_ServiceErrorsMapToCodes(t *testing.T) {
	for err, want := range map[error]int{ErrNotReady: 503, errors.New("boom"): 500} {
		h := server.NewHandler(quiet, nil, NewHandler(failingLister{err}, quiet).Register)
		if rec := get(h, "/v1/pokemon"); rec.Code != want {
			t.Errorf("%v: status %d, want %d", err, rec.Code, want)
		}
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

// --- Job ---

func newJob(e *env, interval, retry time.Duration) *SyncJob {
	return &SyncJob{Syncer: e.svc, Interval: interval, RetryInterval: retry, Log: quiet}
}

// runJob starts j and returns a stop func that cancels and waits for Run.
func runJob(t *testing.T, j *SyncJob) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); j.Run(ctx) }()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("job did not stop after context cancel")
		}
	}
}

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

func TestJob_SyncsAtStartupWhenEmptyThenPeriodicallyAndStopsOnCancel(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "a"), nil)
	stop := runJob(t, newJob(e, 20*time.Millisecond, time.Hour))
	waitFor(t, "first sync", func() bool { ok, _ := e.db.CatalogSynced(t.Context()); return ok })
	waitFor(t, "periodic syncs", func() bool { return e.cat.calls.Load() >= 3 })
	stop()
	n := e.cat.calls.Load()
	time.Sleep(60 * time.Millisecond)
	if e.cat.calls.Load() != n {
		t.Error("job kept syncing after cancel")
	}
}

func TestJob_SkipsStartupSyncWhenCatalogIsFresh(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "a"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	before := e.cat.calls.Load()
	stop := runJob(t, newJob(e, time.Hour, time.Hour))
	time.Sleep(50 * time.Millisecond)
	stop()
	if e.cat.calls.Load() != before {
		t.Error("fresh catalog was re-synced at startup")
	}
}

func TestJob_SyncsAtStartupWhenCatalogIsStale(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "a"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	e.clk.Advance(48 * time.Hour)
	before := e.cat.calls.Load()
	stop := runJob(t, newJob(e, 24*time.Hour, time.Hour))
	defer stop()
	waitFor(t, "stale resync", func() bool { return e.cat.calls.Load() > before })
}

func TestJob_RetriesAfterFailureUsingRetryInterval(t *testing.T) {
	e := newEnv(t)
	e.cat.set(nil, pokeapi.ErrUpstream)
	stop := runJob(t, newJob(e, time.Hour, 10*time.Millisecond))
	defer stop()
	waitFor(t, "2 failed attempts", func() bool { return e.cat.calls.Load() >= 2 })
	if ok, _ := e.db.CatalogSynced(t.Context()); ok {
		t.Fatal("synced despite failures")
	}
	e.cat.set(li(1, "a"), nil)
	waitFor(t, "recovery", func() bool { ok, _ := e.db.CatalogSynced(t.Context()); return ok })
}

type blockingSyncer struct{ started chan struct{} }

func (b blockingSyncer) CatalogDue(context.Context, time.Duration) (bool, error) { return true, nil }
func (b blockingSyncer) SyncCatalog(ctx context.Context) error {
	close(b.started)
	<-ctx.Done()
	return ctx.Err()
}

func TestJob_CancelDuringSyncStopsPromptly(t *testing.T) {
	b := blockingSyncer{started: make(chan struct{})}
	stop := runJob(t, &SyncJob{Syncer: b, Interval: time.Hour, RetryInterval: time.Hour, Log: quiet})
	<-b.started
	stop()
}

type dueErrSyncer struct{ calls atomic.Int32 }

func (d *dueErrSyncer) CatalogDue(context.Context, time.Duration) (bool, error) {
	return false, errors.New("db down")
}
func (d *dueErrSyncer) SyncCatalog(context.Context) error { d.calls.Add(1); return nil }

func TestJob_DueCheckErrorStillSyncs(t *testing.T) {
	s := &dueErrSyncer{}
	stop := runJob(t, &SyncJob{Syncer: s, Interval: time.Hour, RetryInterval: time.Hour, Log: quiet})
	defer stop()
	waitFor(t, "sync", func() bool { return s.calls.Load() >= 1 })
}

func jobByName(reg *jobstatus.Registry, name string) (jobstatus.Job, bool) {
	for _, j := range reg.Snapshot() {
		if j.Name == name {
			return j, true
		}
	}
	return jobstatus.Job{}, false
}

func TestJob_ReportsSyncSuccessAndFailureToStatus(t *testing.T) {
	e := newEnv(t)
	reg := jobstatus.NewRegistry(e.clk)
	e.cat.set(nil, pokeapi.ErrUpstream)
	j := newJob(e, time.Hour, 10*time.Millisecond)
	j.Status = reg
	stop := runJob(t, j)
	defer stop()
	waitFor(t, "failed run reported", func() bool {
		s, ok := jobByName(reg, JobSync)
		return ok && s.Runs >= 1 && s.LastError != ""
	})
	e.cat.set(li(1, "a"), nil)
	waitFor(t, "recovered run reported", func() bool {
		s, _ := jobByName(reg, JobSync)
		return s.Runs >= 2 && s.LastError == "" && !s.NextRun.IsZero()
	})
}

func TestJob_ReportsWarmupToStatus(t *testing.T) {
	e := newEnv(t)
	reg := jobstatus.NewRegistry(e.clk)
	e.cat.set(li(1, "a"), nil)
	w := &fakeWarmer{}
	j := newJob(e, time.Hour, time.Hour)
	j.Status, j.Warmer = reg, w
	stop := runJob(t, j)
	defer stop()
	waitFor(t, "warmup reported", func() bool {
		s, ok := jobByName(reg, JobWarmup)
		return ok && s.Runs >= 1 && w.calls.Load() >= 1
	})
}
