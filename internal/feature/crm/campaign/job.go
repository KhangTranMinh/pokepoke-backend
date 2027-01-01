package campaign

// Job 30 giây. Trạng thái nằm trong DB nên restart giữa chừng thì chạy tiếp. Mỗi lượt làm một lượng có hạn; mỗi
// quyết định là một transaction ngắn vì SQLite chỉ có một nơi ghi.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

// JobName is the job name on the /admin dashboard.
const JobName = "campaigns"

// DefaultJobInterval is how often the campaigns are looked at.
const DefaultJobInterval = 30 * time.Second

// dueLimit is the most entries of one campaign decided in a pass.
const dueLimit = 500

// RunOnce enters and decides what is due, campaign by campaign. A campaign that
// fails (for example on its segment) does not stop the others.
func (s *Service) RunOnce(ctx context.Context) error {
	// Heals the in-memory set after anything that did not go through the service.
	if err := s.reload(ctx); err != nil {
		return err
	}
	stop, err := s.Stopped(ctx)
	if err != nil || stop.On {
		return err
	}
	list, err := s.store.Reading().ListRunningCampaigns(ctx, MaxCampaigns)
	if err != nil {
		return fmt.Errorf("list running campaigns: %w", err)
	}
	var errs []error
	for _, c := range list {
		if err := s.runCampaign(ctx, c); err != nil {
			errs = append(errs, fmt.Errorf("campaign %d: %w", c.ID, err))
		}
		if ctx.Err() != nil {
			break
		}
	}
	return errors.Join(errs...)
}

func (s *Service) runCampaign(ctx context.Context, c sqlc.Campaign) error {
	enrollErr := s.enroll(ctx, c)
	a := s.audienceOf(ctx, c)
	due, err := s.store.Reading().ListDueEntries(ctx, sqlc.ListDueEntriesParams{CampaignID: c.ID, Now: millis(s.clk.Now()), RowLimit: dueLimit})
	if err != nil {
		return fmt.Errorf("list due entries: %w", err)
	}
	errs := []error{enrollErr, a.broken}
	for _, e := range due {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.decide(ctx, c, a, e); err != nil {
			errs = append(errs, err)
			break // most likely the database: try again on the next pass
		}
	}
	if err := s.endIfFinished(ctx, c); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// EnrollJob runs RunOnce at startup and then every Interval.
type EnrollJob struct {
	Service  *Service
	Interval time.Duration
	Log      *slog.Logger
	Status   *jobstatus.Registry // optional
}

// Run blocks until ctx is cancelled.
func (j *EnrollJob) Run(ctx context.Context) {
	j.Status.Register(JobName)
	for {
		j.Status.Start(JobName)
		err := j.Service.RunOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			j.Log.ErrorContext(ctx, "campaign pass failed", "error", err)
		}
		j.Status.Finish(JobName, err)
		j.Status.SetNextIn(JobName, j.Interval)
		select {
		case <-ctx.Done():
			return
		case <-time.After(j.Interval):
		}
	}
}
