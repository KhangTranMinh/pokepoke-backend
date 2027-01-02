package campaign

// Xem trước nội dung, với giá trị mẫu hoặc của một tài khoản test. Gửi thử: service_test_send.go.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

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

// Devices counts the registered push devices and their accounts.
func (s *Service) Devices(ctx context.Context) (devices, accounts int64, err error) {
	n, err := s.store.Reading().CountDeviceTokens(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("count devices: %w", err)
	}
	return n.Devices, n.Accounts, nil
}
