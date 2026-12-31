package campaign

// Chờ 0 phút: tin phải có TRƯỚC khi response của request gây ra sự kiện được gửi (idea-crm.md §5 "Ví dụ hết
// credit"). events báo "request này vừa ghi sự kiện X" (Noted, không chạm DB); ngay trước khi ghi response,
// middleware gọi Instant, lúc đó transaction của handler đã commit.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// RunInstant enters and decides, for one user, the running campaigns without a
// wait whose trigger is one of the event names.
func (s *Service) RunInstant(ctx context.Context, userID string, names map[string]bool) error {
	list, err := s.store.Reading().ListRunningCampaigns(ctx, MaxCampaigns)
	if err != nil {
		return fmt.Errorf("list running campaigns: %w", err)
	}
	var errs []error
	for _, c := range list {
		name, key, detail := journey.StepEvent(c.TriggerEvent)
		if c.Kind != KindBehaviour || c.WaitSeconds != 0 || !names[name] {
			continue
		}
		rows, err := s.store.Reading().ListUserTriggerEvents(ctx, sqlc.ListUserTriggerEventsParams{
			UserID: sql.NullString{String: userID, Valid: true}, Name: name, DetailKey: key, Detail: detail,
			Since: max(c.StartedAt, millis(s.clk.Now().Add(-instantWindow))),
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("list trigger events: %w", err))
			continue
		}
		if len(rows) == 0 {
			continue
		}
		events := make([]trigger, len(rows))
		for i, r := range rows {
			events[i] = trigger{r.ID, userID, r.OccurredAt}
		}
		err = s.store.InTx(ctx, func(tx *sql.Tx) error {
			state, err := sqlc.New(tx).GetCrmState(ctx)
			if err != nil || state.Stopped != 0 {
				return err
			}
			cur, err := getRow(ctx, sqlc.New(tx), c.ID)
			if err != nil || cur.Status != StatusRunning {
				return err
			}
			return s.enterTriggers(ctx, tx, c, events)
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("enter campaign %d: %w", c.ID, err))
			continue
		}
		due, err := s.store.Reading().ListUserDueEntries(ctx, sqlc.ListUserDueEntriesParams{CampaignID: c.ID, UserID: userID, Now: millis(s.clk.Now())})
		if err != nil {
			errs = append(errs, fmt.Errorf("list due entries: %w", err))
			continue
		}
		a := s.audienceOf(ctx, c)
		for _, e := range due {
			errs = append(errs, s.decide(ctx, c, a, e))
		}
	}
	return errors.Join(errs...)
}
