package auth

import (
	"context"
	"log/slog"
	"time"
)

// DefaultCleanupInterval is how often expired sessions are deleted (plan.md §7.7: daily).
const DefaultCleanupInterval = 24 * time.Hour

// Cleaner deletes expired sessions (implemented by *Service).
type Cleaner interface {
	CleanupExpired(ctx context.Context) (int64, error)
}

// ExtraCleanup is another daily cleanup that shares the job's schedule
// (e.g. heartbeat installations silent for 90 days, plan.md §8b).
type ExtraCleanup struct {
	Name    string // used in log lines
	Cleaner Cleaner
}

// CleanupJob deletes expired sessions (and every Extra cleanup) at startup and
// then every Interval.
type CleanupJob struct {
	Cleaner  Cleaner
	Extra    []ExtraCleanup
	Interval time.Duration
	Log      *slog.Logger
}

// Run blocks until ctx is cancelled. Run it in a goroutine and wait for it
// before closing the database.
func (j *CleanupJob) Run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		n, err := j.Cleaner.CleanupExpired(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			j.Log.ErrorContext(ctx, "session cleanup failed", "error", err)
		case n > 0:
			j.Log.InfoContext(ctx, "expired sessions deleted", "count", n)
		}
		for _, x := range j.Extra {
			n, err := x.Cleaner.CleanupExpired(ctx)
			switch {
			case ctx.Err() != nil:
				return
			case err != nil:
				j.Log.ErrorContext(ctx, x.Name+" cleanup failed", "error", err)
			case n > 0:
				j.Log.InfoContext(ctx, x.Name+" cleanup deleted rows", "count", n)
			}
		}
		timer.Reset(j.Interval)
	}
}
