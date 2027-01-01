package payment

// Job 5 giây: hoàn tất thẻ xử lý chậm và đóng thanh toán quá 15 phút. Chỉ chờ giữa hai lượt, không bao giờ
// chờ trong transaction (pool ghi có một kết nối).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

// JobName is the job name on the /admin dashboard.
const JobName = "payments"

// DefaultJobInterval is how often slow and expired payments are looked at.
const DefaultJobInterval = 5 * time.Second

// PendingJob runs RunOnce at startup and then every Interval.
type PendingJob struct {
	Service  *Service
	Interval time.Duration
	Log      *slog.Logger
	Status   *jobstatus.Registry // optional
}

// Run blocks until ctx is cancelled.
func (j *PendingJob) Run(ctx context.Context) {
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

// RunOnce expires unpaid payments and finishes the slow charges that are due.
// Everything it needs is in the database, so it goes on after a restart.
func (s *Service) RunOnce(ctx context.Context) (expired int64, finished int, err error) {
	now := s.clk.Now().UnixMilli()
	expired, err = s.store.ExpirePayments(ctx, now)
	if err != nil {
		return 0, 0, err
	}
	due, err := s.store.DuePayments(ctx, now)
	if err != nil {
		return expired, 0, err
	}
	var errs []error
	for _, id := range due {
		if ctx.Err() != nil {
			return expired, finished, ctx.Err()
		}
		done := false
		err := s.updatePayment(ctx, id, func(tx *sql.Tx, p *db.Payment) error {
			if p.Status != PaymentProcessing {
				return errStale
			}
			if err := s.charge(ctx, tx, p, p.CardID, ""); err != nil {
				return err
			}
			done = p.Status != PaymentProcessing
			return nil
		})
		switch {
		case err != nil: // one broken payment does not stop the others
			errs = append(errs, fmt.Errorf("finish payment %s: %w", id, err))
		case done:
			finished++
		}
	}
	return expired, finished, errors.Join(errs...)
}
