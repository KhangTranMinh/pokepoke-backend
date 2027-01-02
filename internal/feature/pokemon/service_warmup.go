package pokemon

// Warmup: tải trước chi tiết của mọi Pokémon còn thiếu (~1.300 con) để list có `types` ngay, không đợi ai mở.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// WarmupWorkers is the number of details fetched in parallel (design.md §5.2).
	WarmupWorkers = 4
	// warmupMaxConsecutiveFailures aborts a warmup while PokeAPI is clearly
	// down (each failed id already costs 3 retries); the next run continues.
	warmupMaxConsecutiveFailures = 20
)

// WarmupResult summarises one warmup run.
type WarmupResult struct {
	Missing  int // ids without a stored detail when the run started
	Fetched  int
	Failed   int
	Aborted  bool // stopped early after repeated failures
	Duration time.Duration
}

// Warmup fetches the detail of every visible id that has none, with at most
// WarmupWorkers in parallel, so the list shows types for all of them. Failed
// ids are logged and skipped (they are retried by the next warmup or on
// demand). It returns when done or when ctx is cancelled.
func (s *Service) Warmup(ctx context.Context) (WarmupResult, error) {
	start := s.clock.Now()
	ids, err := s.store.MissingDetailIDs(ctx)
	if err != nil {
		return WarmupResult{}, fmt.Errorf("warmup: %w", err)
	}
	res := WarmupResult{Missing: len(ids)}
	var fetched, failed, consecutive atomic.Int64
	// Worker pool: vòng lặp feed đẩy id vào channel `work`, 4 goroutine cùng lấy ra xử lý.
	// close(work) báo hết việc để các vòng `range work` kết thúc; wg.Wait() chờ cả 4 xong.
	// atomic.Int64 vì nhiều goroutine cùng tăng một biến đếm.
	work := make(chan int64)
	var wg sync.WaitGroup
	for range WarmupWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range work {
				if _, err := s.await(ctx, id); err != nil {
					if ctx.Err() != nil {
						return
					}
					failed.Add(1)
					consecutive.Add(1)
					s.log.WarnContext(ctx, "warmup: detail skipped", "pokemonId", id, "error", err)
					continue
				}
				fetched.Add(1)
				consecutive.Store(0)
			}
		}()
	}
feed:
	for _, id := range ids {
		if consecutive.Load() >= warmupMaxConsecutiveFailures {
			res.Aborted = true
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
	res.Fetched, res.Failed = int(fetched.Load()), int(failed.Load())
	res.Duration = s.clock.Now().Sub(start)
	if err := ctx.Err(); err != nil {
		return res, err
	}
	return res, nil
}

// WarmupAndLog runs Warmup and logs the summary.
func (s *Service) WarmupAndLog(ctx context.Context) {
	res, err := s.Warmup(ctx)
	attrs := []any{"missing", res.Missing, "fetched", res.Fetched, "failed", res.Failed, "aborted", res.Aborted, "duration", res.Duration.String()}
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		s.log.Info("detail warmup stopped", attrs...)
	case err != nil:
		s.log.Error("detail warmup failed", append(attrs, "error", err)...)
	default:
		s.log.Info("detail warmup done", attrs...)
	}
}
