package campaign

// Xem trước (giá trị mẫu hoặc của một tài khoản test) và "gửi thử" cho tài khoản test. Tin thử không tính vào
// số liệu, không cần chiến dịch đang chạy.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// sample are the values of a preview without an account.
var sample = map[string]string{VarName: "An", VarCredit: "120", VarReward: "Pikachu"}

func testUser(ctx context.Context, q *sqlc.Queries, userID string) error {
	u, err := q.GetCampaignUser(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (!u.TestAccount || u.Demo != 0) {
		return ErrNotTestAccount
	}
	if err != nil {
		return fmt.Errorf("campaign user: %w", err)
	}
	return nil
}

// Preview is a message in every language it has.
type Preview struct {
	Campaign Campaign
	Texts    []PreviewText
}

// PreviewText is one language, filled in. Empty lists the variables that had no
// value, so the fallback is shown.
type PreviewText struct {
	Lang, Title, Body, Button string
	Empty                     []string
}

// Preview fills the message with sample values, or with those of a test
// account.
func (s *Service) Preview(ctx context.Context, id int64, userID string) (Preview, error) {
	c, err := s.Get(ctx, id)
	if err != nil {
		return Preview{}, err
	}
	if c.Err != nil {
		return Preview{Campaign: c}, nil
	}
	values := sample
	if userID != "" {
		if err := testUser(ctx, s.store.Reading(), userID); err != nil {
			return Preview{}, err
		}
		if values, _, err = s.values(ctx, userID); err != nil {
			return Preview{}, err
		}
	}
	out := Preview{Campaign: c}
	for _, l := range []struct {
		lang string
		text Text
	}{{LangVI, c.Content.VI}, {LangEN, c.Content.EN}} {
		if l.text.Empty() {
			continue
		}
		p := PreviewText{Lang: l.lang, Title: l.text.Render(l.text.Title, values), Body: l.text.Render(l.text.Body, values), Button: l.text.Render(l.text.Button, values)}
		for _, v := range variables {
			if values[v] == "" && l.text.Fallbacks[v] != "" {
				p.Empty = append(p.Empty, v)
			}
		}
		out.Texts = append(out.Texts, p)
	}
	return out, nil
}

// SendTest puts the campaign's message in the inbox of a test account now.
func (s *Service) SendTest(ctx context.Context, id int64, userID string) error {
	now := millis(s.clk.Now())
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		q := sqlc.New(tx)
		c, err := getRow(ctx, q, id)
		if err != nil {
			return err
		}
		if state, err := q.GetCrmState(ctx); err != nil {
			return err
		} else if state.Stopped != 0 {
			return ErrStopped
		}
		if err := testUser(ctx, q, userID); err != nil {
			return err
		}
		occurrence, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("generate occurrence: %w", err)
		}
		entry, err := q.InsertEntry(ctx, sqlc.InsertEntryParams{CampaignID: id, UserID: userID, Occurrence: "test:" + occurrence.String(),
			OccurredAt: now, DueAt: now, State: StateSent, Test: 1, DecidedAt: now, CreatedAt: now})
		if err != nil {
			return fmt.Errorf("insert test entry: %w", err)
		}
		return insertMessage(ctx, q, entry, id, userID, true, now, now+c.ExpirySeconds*1000)
	})
	if err != nil {
		return fmt.Errorf("send test: %w", err)
	}
	s.refresh(ctx, userID)
	return nil
}
