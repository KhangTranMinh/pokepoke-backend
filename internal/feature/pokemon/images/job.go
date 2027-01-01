package images

// Job tải ảnh. Trạng thái nằm ở cột pokemon.image_status: pending -> cached (có ảnh) hoặc missing (nguồn 404).
// Lỗi mạng thì giữ pending để lượt sau thử lại, nên restart giữa chừng không mất gì.
// Phần worker pool giống internal/feature/pokemon/warmup.go.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

// Job defaults (design.md §5.3: 2 downloads in parallel).
const (
	DefaultWorkers = 2
	// pendingBatch bounds the ids read per pass (the whole catalog fits).
	pendingBatch = 5000
	// maxConsecutiveFailures ends a pass early while the source is down.
	maxConsecutiveFailures = 10
)

// JobName is the job name on the /admin dashboard (internal/platform/monitor/jobstatus).
const JobName = "image cache"

// Repo is the persistence the job needs (implemented by *db.DB).
type Repo interface {
	PendingImageIDs(ctx context.Context, limit int) ([]int64, error)
	SetImageStatus(ctx context.Context, id int64, status string) error
}

// Files stores downloaded images (implemented by Store).
type Files interface {
	Save(id int64, artwork, thumb []byte) error
}

// Result summarises one pass.
type Result struct{ Cached, Missing, Failed int }

// DownloadJob downloads every pending image in catalog order (first page first), then
// idles and checks again, so ids added by a later catalog sync get their
// images too. 404 -> missing; any other failure leaves the id pending and is
// retried on a later pass.
type DownloadJob struct {
	Repo    Repo
	Source  Source
	Files   Files
	Workers int           // default DefaultWorkers
	Idle    time.Duration // wait after a pass with nothing left to do
	Retry   time.Duration // wait after a pass with failures
	Log     *slog.Logger
	// Status, when set, receives every pass for the dashboard.
	Status *jobstatus.Registry
}

// Run blocks until ctx is cancelled. Run it in a goroutine and wait for it
// before closing the database.
func (j *DownloadJob) Run(ctx context.Context) {
	j.Status.Register(JobName)
	for {
		j.Status.Start(JobName)
		res, err := j.RunOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		passErr := err
		if err == nil && res.Failed > 0 {
			passErr = fmt.Errorf("%d images failed to download (cached %d, missing %d)", res.Failed, res.Cached, res.Missing)
		}
		j.Status.Finish(JobName, passErr)
		wait := j.Idle
		switch {
		case err != nil:
			j.Log.ErrorContext(ctx, "image cache pass failed", "error", err)
			wait = j.Retry
		case res.Failed > 0:
			wait = j.Retry
		}
		if res.Cached+res.Missing+res.Failed > 0 {
			j.Log.InfoContext(ctx, "image cache pass", "cached", res.Cached, "missing", res.Missing, "failed", res.Failed)
		}
		if err == nil && res.Failed == 0 && res.Cached+res.Missing > 0 {
			continue // made progress and nothing failed: look again right away
		}
		j.Status.SetNextIn(JobName, wait)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// RunOnce makes one pass over the pending images.
func (j *DownloadJob) RunOnce(ctx context.Context) (Result, error) {
	ids, err := j.Repo.PendingImageIDs(ctx, pendingBatch)
	if err != nil {
		return Result{}, err
	}
	workers := j.Workers
	if workers < 1 {
		workers = DefaultWorkers
	}
	var cached, missing, failed, consecutive atomic.Int64
	work := make(chan int64)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range work {
				switch err := j.one(ctx, id); {
				case err == nil:
					cached.Add(1)
					consecutive.Store(0)
				case errors.Is(err, ErrNotFound):
					missing.Add(1)
					consecutive.Store(0)
				case ctx.Err() != nil:
					return
				default:
					failed.Add(1)
					consecutive.Add(1)
					j.Log.WarnContext(ctx, "image skipped, stays pending", "pokemonId", id, "error", err)
				}
			}
		}()
	}
feed:
	for _, id := range ids {
		if consecutive.Load() >= maxConsecutiveFailures {
			break
		}
		select {
		case work <- id:
		case <-ctx.Done():
			break feed
		}
	}
	close(work)
	wg.Wait()
	return Result{Cached: int(cached.Load()), Missing: int(missing.Load()), Failed: int(failed.Load())}, nil
}

// one downloads, stores and records a single image. ErrNotFound marks it missing.
func (j *DownloadJob) one(ctx context.Context, id int64) error {
	art, err := j.Source.Fetch(ctx, id)
	if errors.Is(err, ErrNotFound) {
		if serr := j.Repo.SetImageStatus(ctx, id, StatusMissing); serr != nil {
			return serr
		}
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	thumb, err := Thumbnail(art)
	if err != nil {
		return err
	}
	if err := j.Files.Save(id, art, thumb); err != nil {
		return err
	}
	return j.Repo.SetImageStatus(ctx, id, StatusCached)
}
