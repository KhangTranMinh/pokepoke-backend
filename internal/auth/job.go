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

// CleanupJob deletes expired sessions at startup and then every Interval.
type CleanupJob struct {
	Cleaner  Cleaner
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
		timer.Reset(j.Interval)
	}
}
