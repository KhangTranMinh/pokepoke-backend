package campaign

// Ai đủ điều kiện → một dòng campaign_entries 'waiting'. Database chặn trùng theo (chiến dịch, user, lần kích
// hoạt), nên chạy lại, chạy song song hay restart giữa chừng đều không tạo dòng thứ hai.
//
//   once:      các thành viên của nhóm, từng trang; con trỏ lưu cùng transaction với các dòng.
//   behaviour: sự kiện kích hoạt theo THỨ TỰ SERVER NHẬN (received_at), nên sự kiện đến muộn vài phút vẫn được
//              thấy; giờ đến hạn tính từ lúc nó XẢY RA.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Bounds of one pass, per campaign.
const (
	memberPage  = 250
	memberPages = 4
	eventPage   = 500
	eventPages  = 2
	// settle: the scan cursor stays this far behind, for a request that stamped
	// its events and then waited for the one writer.
	settle = time.Minute
)

// occurrence of a one-off campaign: one per user.
const occurrenceOnce = "once"

func (s *Service) enroll(ctx context.Context, c sqlc.Campaign) error {
	if c.Kind == KindOnce {
		return s.enrollMembers(ctx, c)
	}
	return s.enrollEvents(ctx, c)
}

func (s *Service) enrollMembers(ctx context.Context, c sqlc.Campaign) error {
	if c.EnrolledAt != 0 || millis(s.clk.Now()) < c.SendAt {
		return nil
	}
	seg, err := s.segments.Get(ctx, c.SegmentID)
	if err != nil {
		return fmt.Errorf("segment %d: %w", c.SegmentID, err)
	}
	if seg.Err != nil {
		return fmt.Errorf("segment %d can not be read: %w", c.SegmentID, seg.Err)
	}
	// The same moment on every page, so "in the last N days" means one thing.
	at, cursor := time.UnixMilli(c.SendAt), c.MemberCursor
	for range memberPages {
		members, err := s.segments.Members(ctx, seg.Definition, at, cursor, memberPage)
		if err != nil {
			return fmt.Errorf("segment %d members: %w", c.SegmentID, err)
		}
		if len(members) > 0 {
			cursor = members[len(members)-1].ID
		}
		done := len(members) < memberPage
		err = s.store.InTx(ctx, func(tx *sql.Tx) error {
			q, now := sqlc.New(tx), millis(s.clk.Now())
			if now, err := getRow(ctx, q, c.ID); err != nil || now.Status != StatusRunning {
				return err
			}
			for _, m := range members {
				if _, err := insertEntry(ctx, q, sqlc.InsertEntryParams{CampaignID: c.ID, UserID: m.ID, Occurrence: occurrenceOnce,
					OccurredAt: c.SendAt, DueAt: c.SendAt, State: StateWaiting, CreatedAt: millis(s.clk.Now())}); err != nil {
					return err
				}
			}
			p := sqlc.SetMemberCursorParams{ID: c.ID, MemberCursor: cursor}
			if done {
				p.EnrolledAt = now
			}
			return q.SetMemberCursor(ctx, p)
		})
		if err != nil {
			return fmt.Errorf("enroll members: %w", err)
		}
		if done {
			return nil
		}
	}
	return nil
}

// insertEntry reports whether the occurrence is new.
func insertEntry(ctx context.Context, q *sqlc.Queries, p sqlc.InsertEntryParams) (bool, error) {
	_, err := q.InsertEntry(ctx, p)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("insert entry: %w", err)
	}
	return true, nil
}

// trigger is one trigger event.
type trigger struct {
	id, userID string
	occurredAt int64
}

// enterTriggers enters the events. The wait of a test account is shortened.
func (s *Service) enterTriggers(ctx context.Context, tx *sql.Tx, c sqlc.Campaign, list []trigger) error {
	q := sqlc.New(tx)
	for _, e := range list {
		u, err := q.GetCampaignUser(ctx, e.userID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("campaign user: %w", err)
		}
		wait := c.WaitSeconds * 1000
		if u.TestAccount {
			wait /= testWaitFactor
		}
		if _, err := insertEntry(ctx, q, sqlc.InsertEntryParams{CampaignID: c.ID, UserID: e.userID, Occurrence: e.id,
			OccurredAt: e.occurredAt, DueAt: e.occurredAt + wait, State: StateWaiting, CreatedAt: millis(s.clk.Now())}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) enrollEvents(ctx context.Context, c sqlc.Campaign) error {
	name, key, detail := journey.StepEvent(c.TriggerEvent)
	after, afterID := c.ScannedUntil, ""
	for range eventPages {
		rows, err := s.store.Reading().ListTriggerEvents(ctx, sqlc.ListTriggerEventsParams{
			Name: name, DetailKey: key, Detail: detail, Since: c.StartedAt, AfterReceived: after, AfterID: afterID, RowLimit: eventPage,
		})
		if err != nil {
			return fmt.Errorf("list trigger events: %w", err)
		}
		list := make([]trigger, 0, len(rows))
		for _, r := range rows {
			list = append(list, trigger{r.ID, r.UserID.String, r.OccurredAt})
			after, afterID = r.ReceivedAt, r.ID
		}
		upTo := millis(s.clk.Now().Add(-settle))
		if len(rows) == eventPage {
			upTo = min(upTo, after)
		}
		err = s.store.InTx(ctx, func(tx *sql.Tx) error {
			q := sqlc.New(tx)
			if now, err := getRow(ctx, q, c.ID); err != nil || now.Status != StatusRunning {
				return err
			}
			if err := s.enterTriggers(ctx, tx, c, list); err != nil {
				return err
			}
			return q.SetScannedUntil(ctx, sqlc.SetScannedUntilParams{ID: c.ID, ScannedUntil: upTo})
		})
		if err != nil {
			return fmt.Errorf("enroll events: %w", err)
		}
		if len(rows) < eventPage {
			return nil
		}
	}
	return nil
}
