package payment

// Job 5 giây: hoàn tất thẻ xử lý chậm và đóng thanh toán quá 15 phút. Chỉ chờ giữa hai lượt, không bao giờ
// chờ trong transaction (pool ghi có một kết nối).

import (
	"context"
	"log/slog"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

// JobName is the job name on the /admin dashboard.
const JobName = "payments"

// DefaultJobInterval is how often slow and expired payments are looked at.
const DefaultJobInterval = 5 * time.Second

// Job runs RunOnce at startup and then every Interval.
type Job struct {
	Service  *Service
	Interval time.Duration
	Log      *slog.Logger
	Status   *jobstatus.Registry // optional
}

// Run blocks until ctx is cancelled.
func (j *Job) Run(ctx context.Context) {
	j.Status.Register(JobName)
	for {
		j.Status.Start(JobName)
		expired, finished, err := j.Service.RunOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			j.Log.ErrorContext(ctx, "payment pass failed", "error", err)
		}
		j.Status.Finish(JobName, err)
		if expired > 0 || finished > 0 {
			j.Log.InfoContext(ctx, "payments updated", "expired", expired, "finished", finished)
		}
		j.Status.SetNextIn(JobName, j.Interval)
		select {
		case <-ctx.Done():
			return
		case <-time.After(j.Interval):
		}
	}
}
