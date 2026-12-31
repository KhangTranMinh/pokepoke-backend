package payment

// Job gia hạn gói, 10 giây một lượt (design.md §13.5). Mỗi gói đến hạn là một transaction riêng: đọc lại gói trong
// đó, nên restart, hai lượt chạy song song hay user vừa bấm hủy đều không làm thu trùng. Mỗi lượt chỉ thu một kỳ
// cho mỗi gói. Gói bị lỗi được hoãn một lúc để không chặn các gói khác.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

// RenewalJobName is the job name on the /admin dashboard.
const RenewalJobName = "subscriptions"

// DefaultRenewalInterval is short so that 3-minute periods are kept.
const DefaultRenewalInterval = 10 * time.Second

const (
	// renewalBatch is the most plans one pass looks at.
	renewalBatch = 100
	// renewalRetry is how long a plan that failed with an error waits.
	renewalRetry = time.Minute
)

// Renewals is what one pass did.
type Renewals struct {
	Renewed, PastDue, Expired int
}

// RenewSubscriptions charges, expires or leaves every plan that is due.
func (s *Service) RenewSubscriptions(ctx context.Context) (Renewals, error) {
	var out Renewals
	due, err := s.store.DueSubscriptions(ctx, s.clk.Now().UnixMilli(), renewalBatch)
	if err != nil {
		return out, err
	}
	var errs []error
	for _, userID := range due {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		status, err := s.renew(ctx, userID)
		if err != nil {
			errs = append(errs, fmt.Errorf("renew subscription of %s: %w", userID, err))
			if err := s.store.PostponeSubscription(ctx, userID, s.clk.Now().Add(renewalRetry).UnixMilli()); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		switch status {
		case SubscriptionActive:
			out.Renewed++
		case SubscriptionPastDue:
			out.PastDue++
		case SubscriptionExpired:
			out.Expired++
		}
	}
	return out, errors.Join(errs...)
}

// renew handles one due plan in one transaction and says what it became, "" =
// nothing was done.
func (s *Service) renew(ctx context.Context, userID string) (status string, err error) {
	err = s.store.InTx(ctx, func(tx *sql.Tx) error {
		sub, found, err := db.SubscriptionTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		now := s.clk.Now()
		// Read again: paid, canceled or deleted since the list was made.
		if !found || sub.Status == SubscriptionExpired || sub.DueAt > now.UnixMilli() {
			return nil
		}
		if sub.Status == SubscriptionCanceled {
			status = SubscriptionExpired
			return s.expireWithEvent(ctx, tx, sub, now)
		}
		test, err := db.TestAccountTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		v, err := renewSale(sub, test, now)
		if err != nil {
			return err
		}
		plan, _ := planByID(v.next.PlanID) // renewSale checked it
		res, err := s.gateway.Charge(ctx, tx, Charge{
			CardID: sub.CardID, Amount: plan.PriceVND, Order: v.next.OrderRef,
			Key: v.next.OrderRef + ":" + strconv.FormatInt(sub.Attempts+1, 10), UserID: userID, Product: plan.ID, Renewal: true,
		})
		if err != nil {
			return fmt.Errorf("charge: %w", err)
		}
		if res.Duplicate || (res.Status != StatusSucceeded && res.Status != StatusDeclined) {
			return fmt.Errorf("charge of %s answered %q (duplicate %v)", v.next.OrderRef, res.Status, res.Duplicate)
		}
		if err := s.renewalLine(ctx, tx, v, plan, res, now); err != nil {
			return err
		}
		switch {
		case res.Status == StatusSucceeded:
			status = SubscriptionActive
			return s.periodPaid(ctx, tx, v, res.Card, "", "", now)
		case sub.Status == SubscriptionPastDue: // the one retry failed too
			status = SubscriptionExpired
			return s.expireWithEvent(ctx, tx, sub, now)
		default:
			status = SubscriptionPastDue
			sub.Status, sub.Attempts, sub.UpdatedAt = SubscriptionPastDue, sub.Attempts+1, now.UnixMilli()
			sub.GraceEndsAt = now.Add(graceOf(sub.TestMode)).UnixMilli()
			sub.DueAt = sub.GraceEndsAt
			return db.PutSubscriptionTx(ctx, tx, sub)
		}
	})
	if err != nil {
		return "", err
	}
	return status, nil
}

// renewalLine writes the history line and the payment event of an automatic
// charge.
func (s *Service) renewalLine(ctx context.Context, tx *sql.Tx, v sale, plan Plan, res Result, now time.Time) error {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("generate transaction id: %w", err)
	}
	line := db.PaymentTransaction{
		ID: id.String(), UserID: v.next.UserID, Kind: v.kind, ProductID: plan.ID, AmountVND: plan.PriceVND,
		Status: TransactionSucceeded, CardID: res.Card.ID, CardLast4: res.Card.Last4,
		PeriodStart: v.next.PeriodStart, PeriodEnd: v.next.PeriodEnd, OrderRef: v.next.OrderRef, CreatedAt: now.UnixMilli(),
	}
	return s.writeLine(ctx, tx, line, res, events.Event{UserID: v.next.UserID})
}

// RenewalJob runs RenewSubscriptions at startup and then every Interval.
type RenewalJob struct {
	Service  *Service
	Interval time.Duration
	Log      *slog.Logger
	Status   *jobstatus.Registry // optional
}

// Run blocks until ctx is cancelled.
func (j *RenewalJob) Run(ctx context.Context) {
	j.Status.Register(RenewalJobName)
	for {
		j.Status.Start(RenewalJobName)
		n, err := j.Service.RenewSubscriptions(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			j.Log.ErrorContext(ctx, "subscription pass failed", "error", err)
		}
		j.Status.Finish(RenewalJobName, err)
		if n != (Renewals{}) {
			j.Log.InfoContext(ctx, "subscriptions updated", "renewed", n.Renewed, "pastDue", n.PastDue, "expired", n.Expired)
		}
		j.Status.SetNextIn(RenewalJobName, j.Interval)
		select {
		case <-ctx.Done():
			return
		case <-time.After(j.Interval):
		}
	}
}
