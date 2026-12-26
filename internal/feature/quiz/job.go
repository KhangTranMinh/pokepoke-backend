package quiz

// Backup DB không gồm ảnh, nên sau khi restore file bóng đen mất hết. Job này vẽ lại những file còn thiếu từ
// ảnh gốc. Ảnh gốc cũng mất thì đặt lại trạng thái "pending" để job ảnh tải lại, lượt sau vẽ tiếp.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/images"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

// JobName is the job name on the /admin dashboard.
const JobName = "quiz silhouettes"

// DefaultJobInterval is how often missing silhouettes are looked for.
const DefaultJobInterval = 10 * time.Minute

// Restore draws every missing silhouette again, disabled quizzes included, and
// returns how many it drew and how many it could not.
func (s *Service) Restore(ctx context.Context) (drawn, failed int, err error) {
	if s.files == nil {
		return 0, 0, ErrNoImages
	}
	list, err := s.store.QuizSilhouettes(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, q := range list {
		if ctx.Err() != nil {
			return drawn, failed, ctx.Err()
		}
		if s.files.HasSilhouette(q.Silhouette) {
			continue
		}
		err := s.draw(q.PokemonID, q.Silhouette)
		if err == nil {
			drawn++
			continue
		}
		failed++
		s.log.WarnContext(ctx, "silhouette not drawn", "quizId", q.QuizID, "error", err)
		if errors.Is(err, fs.ErrNotExist) && q.ImageStatus == images.StatusCached {
			if err := s.store.SetImageStatus(ctx, q.PokemonID, images.StatusPending); err != nil {
				return drawn, failed, err
			}
		}
	}
	return drawn, failed, nil
}

// SilhouetteJob runs Restore at startup and then every Interval.
type SilhouetteJob struct {
	Service  *Service
	Interval time.Duration
	Log      *slog.Logger
	Status   *jobstatus.Registry // optional
}

// Run blocks until ctx is cancelled.
func (j *SilhouetteJob) Run(ctx context.Context) {
	j.Status.Register(JobName)
	for {
		j.Status.Start(JobName)
		drawn, failed, err := j.Service.Restore(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			j.Log.ErrorContext(ctx, "silhouette pass failed", "error", err)
		} else if failed > 0 {
			err = fmt.Errorf("%d silhouettes could not be drawn", failed)
		}
		j.Status.Finish(JobName, err)
		if drawn > 0 {
			j.Log.InfoContext(ctx, "silhouettes drawn again", "drawn", drawn)
		}
		j.Status.SetNextIn(JobName, j.Interval)
		select {
		case <-ctx.Done():
			return
		case <-time.After(j.Interval):
		}
	}
}
