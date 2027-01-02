package payment

// Các nút trên trang /pay: trả bằng thẻ, nhập mã, đổi thẻ, hủy. Form cũ thì bỏ qua (errStale).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Why the page refused a form without charging anything.
const (
	noticeNotTestCard  = "not_test_card"
	noticeWrongCard    = "wrong_card"
	noticeCodeRequired = "code_required"
)

// updatePayment reads payment id inside a write transaction, lets fn change it and
// stores it. errStale from fn leaves everything as it is and is not an error.
func (s *Service) updatePayment(ctx context.Context, id string, fn func(tx *sql.Tx, p *db.Payment) error) error {
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		p, ok, err := db.PaymentTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if !ok { // deleted with its account
			return errStale
		}
		if err := fn(tx, &p); err != nil {
			return err
		}
		p.UpdatedAt = s.clk.Now().UnixMilli()
		return db.UpdatePaymentTx(ctx, tx, p)
	})
	if errors.Is(err, errStale) {
		return nil
	}
	return err
}

// checkOpen reports whether p can still be paid by the form made after `seen` wrong
// tries (-1 = whatever the form).
func (s *Service) checkOpen(p db.Payment, seen int64) error {
	if s.status(p) != PaymentPending || (seen >= 0 && p.Failures != seen) {
		return errStale
	}
	return nil
}

// failTry counts a wrong try; one too many cancels the payment.
func failTry(p *db.Payment) {
	p.Failures++
	p.Status = PaymentPending
	if p.Failures > MaxFailures {
		p.Status, p.CardID = PaymentCanceled, 0
	}
}

// PayWithCard is the card form of the page. p is what byToken returned, seen
// the failure count the form was made with. The card details go no further than
// Gateway.Verify.
func (s *Service) PayWithCard(ctx context.Context, p db.Payment, seen int64, d Details) error {
	if s.checkOpen(p, seen) != nil {
		return nil
	}
	card, err := s.gateway.Verify(ctx, d)
	notice := ""
	switch {
	case errors.Is(err, ErrNotTestCard):
		notice = noticeNotTestCard
	case errors.Is(err, ErrWrongCard):
		notice = noticeWrongCard
	case err != nil:
		return fmt.Errorf("pay: %w", err)
	}
	return s.updatePayment(ctx, p.ID, func(tx *sql.Tx, p *db.Payment) error {
		if err := s.checkOpen(*p, seen); err != nil {
			return err
		}
		if notice != "" {
			p.Notice, p.CardID = notice, 0
			failTry(p)
			return nil
		}
		return s.charge(ctx, tx, p, card.ID, "")
	})
}

// PayWithCode is the one-time code form of the page.
func (s *Service) PayWithCode(ctx context.Context, p db.Payment, seen int64, code string) error {
	code = strings.TrimSpace(code)
	return s.updatePayment(ctx, p.ID, func(tx *sql.Tx, p *db.Payment) error {
		if err := s.checkOpen(*p, seen); err != nil {
			return err
		}
		if p.CardID == 0 {
			return errStale
		}
		if code == "" {
			p.Notice = noticeCodeRequired
			return nil
		}
		return s.charge(ctx, tx, p, p.CardID, code)
	})
}

// Cancel is the cancel button of the page.
func (s *Service) Cancel(ctx context.Context, p db.Payment) error {
	return s.updatePayment(ctx, p.ID, func(_ *sql.Tx, p *db.Payment) error {
		if err := s.checkOpen(*p, -1); err != nil {
			return err
		}
		p.Status, p.CardID, p.Notice = PaymentCanceled, 0, ""
		return nil
	})
}

// ChangeCard leaves the code step to type another card.
func (s *Service) ChangeCard(ctx context.Context, p db.Payment) error {
	return s.updatePayment(ctx, p.ID, func(_ *sql.Tx, p *db.Payment) error {
		if err := s.checkOpen(*p, -1); err != nil {
			return err
		}
		p.CardID, p.Notice = 0, ""
		return nil
	})
}
