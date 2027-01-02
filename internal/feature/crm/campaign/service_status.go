package campaign

// Đổi trạng thái: nháp, chạy, tạm dừng, kết thúc.

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Actions of SetStatus.
const (
	ActionStart = "start" // also resumes
	ActionPause = "pause"
	ActionEnd   = "end"
)

// SetStatus moves a campaign: draft → running ⇄ paused → ended. Ending also
// cancels what is waiting.
func (s *Service) SetStatus(ctx context.Context, id, revision int64, action, actor string) error {
	now := s.clk.Now()
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		q := sqlc.New(tx)
		r, err := getRow(ctx, q, id)
		if err != nil {
			return err
		}
		if r.Revision != revision {
			return ErrStale
		}
		p := sqlc.SetCampaignStatusParams{ID: id, StartedAt: r.StartedAt, ScannedUntil: r.ScannedUntil, SendAt: r.SendAt, At: millis(now), Actor: actor}
		switch {
		case action == ActionStart && (r.Status == StatusDraft || r.Status == StatusPaused):
			d, err := definitionOf(r)
			if err != nil {
				return fmt.Errorf("stored content: %w", err)
			}
			if err := d.Validate(); err != nil {
				return err
			}
			if err := checkSegment(ctx, tx, r.SegmentID); err != nil {
				return err
			}
			p.Status = StatusRunning
			if r.Status == StatusDraft {
				p.StartedAt, p.ScannedUntil = millis(now), millis(now)
				if r.Kind == KindOnce {
					if p.SendAt == 0 {
						p.SendAt = millis(now)
					}
					if p.SendAt+r.ExpirySeconds*1000 <= millis(now) {
						return ErrTooLate
					}
				}
			}
		case action == ActionPause && r.Status == StatusRunning:
			p.Status = StatusPaused
		case action == ActionEnd && r.Status != StatusEnded:
			p.Status = StatusEnded
			if err := q.CancelWaitingEntries(ctx, sqlc.CancelWaitingEntriesParams{CampaignID: id, Reason: ReasonEnded, At: millis(now)}); err != nil {
				return fmt.Errorf("cancel entries: %w", err)
			}
			if err := q.CancelCampaignMessages(ctx, sqlc.CancelCampaignMessagesParams{CampaignID: id, Reason: ReasonEnded, At: millis(now)}); err != nil {
				return fmt.Errorf("cancel messages: %w", err)
			}
		default:
			return ErrStatus
		}
		return q.SetCampaignStatus(ctx, p)
	})
	if err != nil {
		return fmt.Errorf("%s campaign: %w", action, err)
	}
	s.reloadAfterWrite(ctx)
	return nil
}

// endIfFinished ends a one-off campaign once everything it had to do is over.
func (s *Service) endIfFinished(ctx context.Context, c sqlc.Campaign) error {
	if c.Kind != KindOnce || millis(s.clk.Now()) < c.SendAt+c.ExpirySeconds*1000 {
		return nil
	}
	return s.store.InTx(ctx, func(tx *sql.Tx) error {
		_, err := sqlc.New(tx).EndFinishedCampaign(ctx, sqlc.EndFinishedCampaignParams{ID: c.ID, At: millis(s.clk.Now())})
		return err
	})
}
