package pokemon

import (
	"context"
	"log/slog"
	"time"
)

// Job timing defaults (plan.md §5.1: every 24 h).
const (
	DefaultSyncInterval = 24 * time.Hour
	// DefaultRetryInterval is the wait after a failed sync (e.g. PokeAPI down
	// at startup, which keeps /health/ready at 503) before trying again.
	DefaultRetryInterval = 5 * time.Minute
)

// Syncer is what the job drives (implemented by *Service).
type Syncer interface {
	SyncCatalog(ctx context.Context) error
	CatalogDue(ctx context.Context, maxAge time.Duration) (bool, error)
}

// Job keeps the catalog fresh: it syncs at startup when the catalog was never
// synced (or the last sync is older than Interval), then every Interval. A
// failed sync is logged and retried after RetryInterval.
type Job struct {
	Syncer        Syncer
	Interval      time.Duration
	RetryInterval time.Duration
	Log           *slog.Logger
}

// Run blocks until ctx is cancelled. Run it in a goroutine and wait for it
// before closing the database.
func (j *Job) Run(ctx context.Context) {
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
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if err := j.Syncer.SyncCatalog(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			j.Log.ErrorContext(ctx, "catalog sync failed", "error", err, "retryIn", j.RetryInterval.String())
			timer.Reset(j.RetryInterval)
			continue
		}
		timer.Reset(j.Interval)
	}
}
