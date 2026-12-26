package rewards

// Backup DB không gồm ảnh, nên sau khi restore file ảnh thẻ mất hết. Job này tải lại những file còn thiếu từ
// TCGdex, dùng địa chỉ ảnh đã lưu trong bảng rewards, giữ nguyên tên file (URL không đổi).

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

// JobName is the job name on the /admin dashboard.
const JobName = "reward images"

// DefaultJobInterval is how often missing card images are looked for.
const DefaultJobInterval = 10 * time.Minute

// Restore downloads every missing card image again, switched off rewards
// included, and returns how many it got and how many it could not.
func (s *Service) Restore(ctx context.Context) (restored, failed int, err error) {
	if s.files == nil {
		return 0, 0, ErrNoImages
	}
	list, err := s.store.RewardImages(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, r := range list {
		if ctx.Err() != nil {
			return restored, failed, ctx.Err()
		}
		if s.files.HasCard(r.ImageFile) {
			continue
		}
		data, err := s.cards.Image(ctx, r.CardImage)
		if err == nil {
			err = s.files.SaveCard(r.ImageFile, data)
		}
		if err != nil {
			failed++
			s.log.WarnContext(ctx, "card image not restored", "rewardId", r.ID, "error", err)
			continue
		}
		restored++
	}
	return restored, failed, nil
}

// ImageJob runs Restore at startup and then every Interval.
type ImageJob struct {
	Service  *Service
	Interval time.Duration
	Log      *slog.Logger
	Status   *jobstatus.Registry // optional
}

// Run blocks until ctx is cancelled.
func (j *ImageJob) Run(ctx context.Context) {
	j.Status.Register(JobName)
	for {
		j.Status.Start(JobName)
		restored, failed, err := j.Service.Restore(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			j.Log.ErrorContext(ctx, "card image pass failed", "error", err)
		} else if failed > 0 {
			err = fmt.Errorf("%d card images could not be downloaded", failed)
		}
		j.Status.Finish(JobName, err)
		if restored > 0 {
			j.Log.InfoContext(ctx, "card images downloaded again", "restored", restored)
		}
		j.Status.SetNextIn(JobName, j.Interval)
		select {
		case <-ctx.Done():
			return
		case <-time.After(j.Interval):
		}
	}
}
