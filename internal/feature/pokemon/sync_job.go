package pokemon

// Job nền: đồng bộ danh sách Pokémon lúc khởi động (nếu cần) rồi mỗi 24 giờ. Giống PeriodicWorkRequest,
// nhưng không cần WorkManager vì process luôn sống: chỉ là vòng lặp với timer trong một goroutine.

import (
	"context"
	"log/slog"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

// Job timing defaults (design.md §5.1: every 24 h).
const (
	DefaultSyncInterval = 24 * time.Hour
	// DefaultRetryInterval is the wait after a failed sync (e.g. PokeAPI down
	// at startup, which keeps /health/ready at 503) before trying again.
	DefaultRetryInterval = 5 * time.Minute
)

// Job names shown on the /admin dashboard (internal/platform/monitor/jobstatus).
const (
	JobSync   = "catalog sync"
	JobWarmup = "detail warmup"
)

// Syncer is what the job drives (implemented by *Service).
type Syncer interface {
	SyncCatalog(ctx context.Context) error
	CatalogDue(ctx context.Context, maxAge time.Duration) (bool, error)
}

// Warmer fetches the details that are still missing (implemented by *Service).
type Warmer interface {
	WarmupAndLog(ctx context.Context)
}

// SyncJob keeps the catalog fresh: it syncs at startup when the catalog was never
// synced (or the last sync is older than Interval), then every Interval. A
// failed sync is logged and retried after RetryInterval.
type SyncJob struct {
	Syncer        Syncer
	Interval      time.Duration
	RetryInterval time.Duration
	Log           *slog.Logger
	// Warmer, when set, runs after every successful sync and at startup when
	// the catalog is fresh (so a restart mid-warmup resumes). It runs in the
	// job goroutine, stops with ctx, and never delays the HTTP server.
	Warmer Warmer
	// Status, when set, receives every sync / warmup run for the dashboard.
	Status *jobstatus.Registry
}

// Run blocks until ctx is cancelled. Run it in a goroutine and wait for it
// before closing the database.
func (j *SyncJob) Run(ctx context.Context) {
	wait := time.Duration(0)
	due, err := j.Syncer.CatalogDue(ctx, j.Interval)
	switch {
	case err != nil:
		j.Log.ErrorContext(ctx, "catalog sync: check failed", "error", err)
	case !due:
		wait = j.Interval
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()
	j.Status.Register(JobSync)
	if j.Warmer != nil {
		j.Status.Register(JobWarmup)
	}
	j.Status.SetNextIn(JobSync, wait)
	if err == nil && !due && j.Warmer != nil {
		j.warm(ctx)
	}
	// Khung chung của mọi job trong project: chờ timer HOẶC lệnh dừng, làm việc, đặt lại timer.
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		j.Status.Start(JobSync)
		if err := j.Syncer.SyncCatalog(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			j.Status.Finish(JobSync, err)
			j.Log.ErrorContext(ctx, "catalog sync failed", "error", err, "retryIn", j.RetryInterval.String())
			timer.Reset(j.RetryInterval)
			j.Status.SetNextIn(JobSync, j.RetryInterval)
			continue
		}
		j.Status.Finish(JobSync, nil)
		timer.Reset(j.Interval)
		j.Status.SetNextIn(JobSync, j.Interval)
		if j.Warmer != nil {
			j.warm(ctx)
		}
	}
}

// warm runs one warmup pass and reports it to Status (WarmupAndLog logs its
// own problems and returns nothing, so the run always counts as successful).
func (j *SyncJob) warm(ctx context.Context) {
	j.Status.Start(JobWarmup)
	j.Warmer.WarmupAndLog(ctx)
	j.Status.Finish(JobWarmup, nil)
}
