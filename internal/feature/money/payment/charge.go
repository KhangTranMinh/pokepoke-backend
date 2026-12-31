package payment

// Thu tiền qua cổng và ghi mọi thứ một lần thu để lại, trong transaction của người gọi.

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// charge asks the gateway for the money of p and applies the answer, all in tx.
// What a plan payment buys is decided here, so it can not buy a plan twice.
func (s *Service) charge(ctx context.Context, tx *sql.Tx, p *db.Payment, cardID int64, code string) error {
	at := s.clk.Now()
	now := at.UnixMilli()
	order := orderPrefix + p.ID
	var plan *sale // nil = a top up
	if p.Kind != KindTopUpPurchase {
		v, ok, err := s.planSale(ctx, tx, *p, at)
		if err != nil {
			return err
		}
		if !ok { // the account got the plan since this payment was made
			p.Status, p.CardID, p.Notice = PaymentCanceled, 0, noticeSubscribed
			return nil
		}
		plan, order = &v, v.next.OrderRef
	}
	c := Charge{
		CardID: cardID, Amount: p.AmountVND, Order: order, UserID: p.UserID, Product: p.ProductID, OTP: code,
		Key: orderPrefix + p.ID + ":" + strconv.FormatInt(p.Failures+1, 10), SubmittedAt: at,
	}
	if p.Status == PaymentProcessing { // the same request again
		c.Key, c.SubmittedAt = p.ChargeKey, time.UnixMilli(p.SubmittedAt)
	}
	res, err := s.gateway.Charge(ctx, tx, c)
	if err != nil {
		return fmt.Errorf("charge: %w", err)
	}
	if plan != nil && res.Duplicate { // an order paid before buys no second period
		return fmt.Errorf("charge: order %s was paid before", order)
	}
	p.Notice, p.CardID, p.CardLast4 = "", res.Card.ID, res.Card.Last4
	switch res.Status {
	case StatusOTPRequired:
		return nil
	case StatusProcessing:
		p.Status, p.ChargeKey, p.SubmittedAt, p.ReadyAt = PaymentProcessing, c.Key, c.SubmittedAt.UnixMilli(), res.ReadyAt.UnixMilli()
		return nil
	case StatusSucceeded:
		p.Status, p.FailureCode = PaymentSucceeded, ""
		return s.settle(ctx, tx, p, plan, res, now)
	case StatusDeclined:
		if err := s.settle(ctx, tx, p, plan, res, now); err != nil {
			return err
		}
		p.FailureCode = res.Failure
		if res.Failure != FailureOTP { // only a wrong code keeps the card
			p.CardID = 0
		}
		failTry(p)
		return nil
	default:
		return fmt.Errorf("charge: unknown status %q", res.Status)
	}
}

// settle writes what a finished charge of a payment leaves behind: the history
// line, what a successful one bought and the event.
func (s *Service) settle(ctx context.Context, tx *sql.Tx, p *db.Payment, plan *sale, res Result, now int64) error {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("generate transaction id: %w", err)
	}
	line := db.PaymentTransaction{
		ID: id.String(), UserID: p.UserID, Kind: p.Kind, ProductID: p.ProductID, AmountVND: p.AmountVND,
		Status: TransactionSucceeded, CardID: res.Card.ID, CardLast4: res.Card.Last4, Credits: p.Credits,
		OrderRef: orderPrefix + p.ID, CreatedAt: now,
	}
	if plan != nil {
		line.Kind, line.OrderRef = plan.kind, plan.next.OrderRef
		line.PeriodStart, line.PeriodEnd = plan.next.PeriodStart, plan.next.PeriodEnd
	}
	from := events.Event{UserID: p.UserID, InstallationID: p.InstallationID, SessionID: p.SessionID}
	if err := s.writeLine(ctx, tx, line, res, from); err != nil {
		return err
	}
	switch {
	case res.Status != StatusSucceeded:
		return nil
	case plan != nil:
		return s.periodPaid(ctx, tx, *plan, res.Card, p.InstallationID, p.SessionID, time.UnixMilli(now))
	}
	if _, err := s.credits.Apply(ctx, tx, credit.Change{
		UserID: p.UserID, Amount: p.Credits, Reason: credit.ReasonTopup, Key: orderPrefix + p.ID,
	}); err != nil {
		return fmt.Errorf("add credit: %w", err)
	}
	return nil
}

// writeLine stores a history line, marked failed when res is a decline, and
// records its payment event for the client of from.
func (s *Service) writeLine(ctx context.Context, tx *sql.Tx, line db.PaymentTransaction, res Result, from events.Event) error {
	from.Name = events.PaymentSucceeded
	from.Properties = map[string]any{"kind": line.Kind, "productId": line.ProductID}
	if res.Status == StatusDeclined {
		line.Status, line.FailureCode = TransactionFailed, res.Failure
		from.Name = events.PaymentFailed
		from.Properties["failureCode"] = res.Failure
	}
	if err := db.InsertPaymentTransactionTx(ctx, tx, line); err != nil {
		return err
	}
	return s.events.Record(ctx, tx, from)
}
