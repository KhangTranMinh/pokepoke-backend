package pokemon

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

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
