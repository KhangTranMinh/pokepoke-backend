package campaign

// Job gửi push của chiến dịch, 30 giây một lượt, tách khỏi job quyết định để lỗi FCM hiện riêng ở /admin. Không
// giữ transaction nào khi gọi mạng.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

// PushJobName is the job name on the /admin dashboard.
const PushJobName = "campaign push"

// pushLimit is the most messages looked at in a pass.
const pushLimit = 200

// errPushConfig is what the dashboard shows while FCM refuses our requests.
var errPushConfig = errors.New("FCM refuses the requests (project, credentials or payload): messages are kept and tried again")

// PushOnce sends the push messages that are due.
func (s *Service) PushOnce(ctx context.Context, sender push.Sender) error {
	stop, err := s.Stopped(ctx)
	if err != nil || stop.On {
		return err
	}
	list, err := s.store.Reading().ListDuePushMessages(ctx, sqlc.ListDuePushMessagesParams{Now: millis(s.clk.Now()), RowLimit: pushLimit})
	if err != nil {
		return fmt.Errorf("list due pushes: %w", err)
	}
	var errs []error
	for _, m := range list {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.pushMessage(ctx, sender, m); err != nil {
			errs = append(errs, fmt.Errorf("message %s: %w", m.ID, err))
			break // most likely the database: try again on the next pass
		}
	}
	broken, err := s.store.Reading().CountPushConfigErrors(ctx)
	if err != nil {
		errs = append(errs, fmt.Errorf("count push errors: %w", err))
	} else if broken > 0 {
		errs = append(errs, errPushConfig)
	}
	return errors.Join(errs...)
}

func (s *Service) pushMessage(ctx context.Context, sender push.Sender, m sqlc.ListDuePushMessagesRow) error {
	var plan *pushPlan
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		plan, err = s.claimPush(ctx, sqlc.New(tx), m)
		return err
	})
	if err != nil || plan == nil {
		return err
	}
	return s.deliver(ctx, sender, m, plan)
}

// PushJob runs PushOnce at startup and then every Interval.
type PushJob struct {
	Service  *Service
	Sender   push.Sender
	Interval time.Duration
	Log      *slog.Logger
	Status   *jobstatus.Registry // optional
}

// Run blocks until ctx is cancelled.
func (j *PushJob) Run(ctx context.Context) {
	j.Status.Register(PushJobName)
	for {
		j.Status.Start(PushJobName)
		err := j.Service.PushOnce(ctx, j.Sender)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			j.Log.ErrorContext(ctx, "campaign push pass failed", "error", err)
		}
		j.Status.Finish(PushJobName, err)
		j.Status.SetNextIn(PushJobName, j.Interval)
		select {
		case <-ctx.Done():
			return
		case <-time.After(j.Interval):
		}
	}
}
