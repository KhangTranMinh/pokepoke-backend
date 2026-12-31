package auth

// Dọn session hết hạn mỗi ngày. Session hết hạn đã bị từ chối ở Refresh rồi; job này chỉ để DB không phình.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

// DefaultCleanupInterval is how often expired sessions are deleted (design.md §7.7: daily).
const DefaultCleanupInterval = 24 * time.Hour

// JobName is the job name on the /admin dashboard (internal/platform/monitor/jobstatus).
const JobName = "daily cleanup"

// Cleaner deletes expired sessions (implemented by *Service).
type Cleaner interface {
	CleanupExpired(ctx context.Context) (int64, error)
}

// ExtraCleanup is another daily cleanup that shares the job's schedule
// (e.g. heartbeat installations silent for 90 days, design.md §8b).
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
	// Status, when set, receives every round for the dashboard.
	Status *jobstatus.Registry
}

// Run blocks until ctx is cancelled. Run it in a goroutine and wait for it
// before closing the database.
func (j *CleanupJob) Run(ctx context.Context) {
	j.Status.Register(JobName)
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		j.Status.Start(JobName)
		err := j.round(ctx)
		if ctx.Err() != nil {
			return
		}
		j.Status.Finish(JobName, err)
		timer.Reset(j.Interval)
		j.Status.SetNextIn(JobName, j.Interval)
	}
}

// round runs the session cleanup and every Extra one; the error joins the
// failures (already logged) for the dashboard.
func (j *CleanupJob) round(ctx context.Context) error {
	var errs []error
	n, err := j.Cleaner.CleanupExpired(ctx)
	switch {
	case ctx.Err() != nil:
		return nil
	case err != nil:
		j.Log.ErrorContext(ctx, "session cleanup failed", "error", err)
		errs = append(errs, fmt.Errorf("session cleanup: %w", err))
	case n > 0:
		j.Log.InfoContext(ctx, "expired sessions deleted", "count", n)
	}
	for _, x := range j.Extra {
		n, err := x.Cleaner.CleanupExpired(ctx)
		switch {
		case ctx.Err() != nil:
			return nil
		case err != nil:
			j.Log.ErrorContext(ctx, x.Name+" cleanup failed", "error", err)
			errs = append(errs, fmt.Errorf("%s cleanup: %w", x.Name, err))
		case n > 0:
			j.Log.InfoContext(ctx, x.Name+" cleanup deleted rows", "count", n)
		}
	}
	return errors.Join(errs...)
}
