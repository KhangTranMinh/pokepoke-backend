package campaign

// Dừng khẩn cấp mọi chiến dịch.

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Stop is the emergency stop of every campaign.
type Stop struct {
	On bool
	At time.Time
	By string
}

// Stopped reads the emergency stop.
func (s *Service) Stopped(ctx context.Context) (Stop, error) {
	r, err := s.store.Reading().GetCrmState(ctx)
	if err != nil {
		return Stop{}, fmt.Errorf("read emergency stop: %w", err)
	}
	return Stop{On: r.Stopped != 0, At: fromMillis(r.ChangedAt), By: r.ChangedBy}, nil
}

// SetStopped switches the emergency stop. Switching it on cancels, for good,
// every message that waits; while it is on nothing is decided or delivered.
func (s *Service) SetStopped(ctx context.Context, on bool, actor string) error {
	now := millis(s.clk.Now())
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		q := sqlc.New(tx)
		var v int64
		if on {
			v = 1
		}
		changed, err := q.SetCrmState(ctx, sqlc.SetCrmStateParams{Stopped: v, At: now, Actor: actor})
		if err != nil || changed == 0 || !on {
			return err
		}
		return q.CancelAllMessages(ctx, sqlc.CancelAllMessagesParams{Reason: ReasonStopped, At: now})
	})
	if err != nil {
		return fmt.Errorf("set emergency stop: %w", err)
	}
	s.reloadAfterWrite(ctx)
	return nil
}
