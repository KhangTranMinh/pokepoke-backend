package payment

// Thu tiền một kỳ của gói: kỳ đầu, kỳ gia hạn, và lúc gói hết hạn.

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// sale is a period that is about to be charged.
type sale struct {
	next  db.Subscription // once paid; the card is filled in then
	kind  string          // of the history line
	event string          // recorded when it succeeds
}

func newSubscriptionID() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("generate subscription id: %w", err)
	}
	return id.String(), nil
}

// startSale is the first period of a new run of plan, paid by order.
func startSale(userID string, plan Plan, order string, test bool, now time.Time) (sale, error) {
	id, err := newSubscriptionID()
	if err != nil {
		return sale{}, err
	}
	end := periodEdge(now, plan.Period, 1, test)
	return sale{
		next: db.Subscription{
			UserID: userID, ID: id, PlanID: plan.ID, Status: SubscriptionActive, AnchorAt: now.UnixMilli(), PeriodNo: 1,
			PeriodStart: now.UnixMilli(), PeriodEnd: end.UnixMilli(), TestMode: test, OrderRef: order,
			CreatedAt: now.UnixMilli(),
		},
		kind: KindSubscriptionPurchase, event: events.SubscriptionStarted,
	}, nil
}

// renewSale is the period after the running one of sub. It goes on from the
// anchor; a change of plan or of the test mark anchors anew at the end of the
// running period. A period that is wholly over (the server was off) is not
// charged: the new one starts now (docs/design.md §13.7).
func renewSale(sub db.Subscription, test bool, now time.Time) (sale, error) {
	plan, ok := planByID(owedPlan(sub))
	if !ok {
		return sale{}, fmt.Errorf("subscription of an unknown plan %q", owedPlan(sub))
	}
	anchor, n := time.UnixMilli(sub.AnchorAt), int(sub.AnchorIndex)+1
	next := sub
	if plan.ID != sub.PlanID || test != sub.TestMode {
		anchor, n = time.UnixMilli(sub.PeriodEnd), 0
	}
	if test != sub.TestMode {
		next.Renewals = 0
	}
	if !periodEdge(anchor, plan.Period, n+1, test).After(now) {
		anchor, n = now, 0
	}
	next.PlanID, next.NextPlanID, next.TestMode = plan.ID, "", test
	next.Status, next.GraceEndsAt, next.Attempts = SubscriptionActive, 0, 0
	next.AnchorAt, next.AnchorIndex = anchor.UnixMilli(), int64(n)
	next.PeriodNo = sub.PeriodNo + 1
	next.PeriodStart = periodEdge(anchor, plan.Period, n, test).UnixMilli()
	next.PeriodEnd = periodEdge(anchor, plan.Period, n+1, test).UnixMilli()
	next.OrderRef = subscriptionOrderPrefix + sub.ID + ":" + strconv.FormatInt(next.PeriodNo, 10)
	next.Renewals++
	return sale{next: next, kind: KindSubscriptionRenewal, event: events.SubscriptionRenewed}, nil
}

// planSale decides, inside tx, what a plan payment buys now. ok is false when
// the account already has what it would buy.
func (s *Service) planSale(ctx context.Context, tx *sql.Tx, p db.Payment, now time.Time) (sale, bool, error) {
	plan, ok := planByID(p.ProductID)
	if !ok {
		return sale{}, false, fmt.Errorf("payment of an unknown plan %q", p.ProductID)
	}
	sub, found, err := db.SubscriptionTx(ctx, tx, p.UserID)
	if err != nil {
		return sale{}, false, err
	}
	what := decidePurchase(sub, found, plan.ID, now)
	if what == purchaseRefuse {
		return sale{}, false, nil
	}
	test, err := db.TestAccountTx(ctx, tx, p.UserID)
	if err != nil {
		return sale{}, false, err
	}
	var out sale
	if what == purchaseRepay {
		out, err = renewSale(sub, test, now)
	} else {
		out, err = startSale(p.UserID, plan, orderPrefix+p.ID, test, now)
	}
	return out, err == nil, err
}

// periodPaid stores what a successful charge of v bought.
func (s *Service) periodPaid(ctx context.Context, tx *sql.Tx, v sale, card Card, installationID, sessionID string, now time.Time) error {
	sub := v.next
	sub.CardID, sub.CardLast4 = card.ID, card.Last4
	sub.DueAt, sub.UpdatedAt = sub.PeriodEnd, now.UnixMilli()
	if sub.TestMode && sub.Renewals >= TestRenewalLimit {
		sub.Status = SubscriptionCanceled // a test account does not renew for ever
	}
	if err := db.PutSubscriptionTx(ctx, tx, sub); err != nil {
		return err
	}
	if err := db.InsertSubscriptionPeriodTx(ctx, tx, db.SubscriptionPeriod{
		UserID: sub.UserID, SubscriptionID: sub.ID, PeriodNo: sub.PeriodNo, PlanID: sub.PlanID, StartsAt: sub.PeriodStart,
		EndsAt: sub.PeriodEnd, TestMode: sub.TestMode, OrderRef: sub.OrderRef, CreatedAt: now.UnixMilli(),
	}); err != nil {
		return err
	}
	return s.events.Record(ctx, tx, events.Event{
		Name: v.event, UserID: sub.UserID, InstallationID: installationID, SessionID: sessionID,
		Properties: map[string]any{"planId": sub.PlanID},
	})
}

// expire ends a plan now, inside tx.
func expire(ctx context.Context, tx *sql.Tx, sub db.Subscription, now time.Time) error {
	sub.Status, sub.NextPlanID, sub.GraceEndsAt, sub.UpdatedAt = SubscriptionExpired, "", 0, now.UnixMilli()
	return db.PutSubscriptionTx(ctx, tx, sub)
}

// expireWithEvent is expire for the ends that are recorded (not a refund).
func (s *Service) expireWithEvent(ctx context.Context, tx *sql.Tx, sub db.Subscription, now time.Time) error {
	if err := expire(ctx, tx, sub, now); err != nil {
		return err
	}
	return s.events.Record(ctx, tx, events.Event{
		Name: events.SubscriptionExpired, UserID: sub.UserID, Properties: map[string]any{"planId": sub.PlanID},
	})
}
