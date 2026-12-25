package payment

// Gói subscription (api.md §19.2, §19.3). Mỗi tài khoản một dòng trong bảng subscriptions.
//
// Luật giữ tiền đúng:
//   - Mỗi kỳ là một "đơn" (order) của cổng thanh toán, thu thành công tối đa một lần: kỳ đầu là
//     "payment:<id>", kỳ sau là "subscription:<id của gói>:<số kỳ>". Số kỳ chỉ tăng.
//   - Thu tiền, đổi gói, ghi kỳ, dòng lịch sử và sự kiện nằm trong MỘT transaction, đọc lại gói ngay trong đó.
//     DB chỉ có một kết nối ghi nên job gia hạn, trang /pay, hủy gói không chen vào giữa nhau được.
//   - Thanh toán mua gói chỉ được quyết định lúc THU: nếu lúc đó user đã có gói rồi thì hủy, không thu.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Statuses of a subscription (api.md §19.3).
const (
	SubscriptionActive   = "active"
	SubscriptionCanceled = "canceled"
	SubscriptionPastDue  = "past_due"
	SubscriptionExpired  = "expired"
)

// Ids of the plans.
const (
	PlanMonthly = "monthly"
	PlanYearly  = "yearly"
)

const (
	subscriptionOrderPrefix = "subscription:"
	// noticeSubscribed is why a plan payment was closed without charging.
	noticeSubscribed = "already_subscribed"
)

var (
	// ErrSubscriptionExists means the account already has this plan or a
	// bigger one.
	ErrSubscriptionExists = errors.New("payment: already subscribed")
	// ErrNoSubscription means there is no plan the action applies to.
	ErrNoSubscription = errors.New("payment: no active subscription")
	// ErrPaymentRequired means the bigger plan has to be bought.
	ErrPaymentRequired = errors.New("payment: the plan has to be bought")
	// ErrUnknownPlan means there is no plan with this id.
	ErrUnknownPlan = errors.New("payment: unknown plan")
)

// statusAt is the status of sub at now: a canceled plan is over when its
// period is, the job writes "expired" a little later.
func statusAt(sub db.Subscription, now time.Time) string {
	if sub.Status == SubscriptionCanceled && now.UnixMilli() >= sub.PeriodEnd {
		return SubscriptionExpired
	}
	return sub.Status
}

// owedPlan is the plan of the next period.
func owedPlan(sub db.Subscription) string {
	if sub.NextPlanID != "" {
		return sub.NextPlanID
	}
	return sub.PlanID
}

// What buying a plan does (api.md §19.2, the table).
type purchase int

const (
	purchaseStart  purchase = iota // a new run of the plan
	purchaseRepay                  // the owed period, with a new card
	purchaseRefuse                 // subscription_exists
)

func decidePurchase(sub db.Subscription, found bool, planID string, now time.Time) purchase {
	if !found || statusAt(sub, now) == SubscriptionExpired {
		return purchaseStart
	}
	if sub.Status == SubscriptionPastDue && owedPlan(sub) == planID {
		return purchaseRepay
	}
	if sub.PlanID == PlanMonthly && planID == PlanYearly {
		return purchaseStart // upgrade at once, the rest of the month is not given back
	}
	return purchaseRefuse
}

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
// charged: the new one starts now (docs/plan.md §13.7).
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

// CurrentPlan is the plan whose benefits userID has now, "" when they have
// none: active, canceled until the period ends, or past_due (grace).
func (s *Service) CurrentPlan(ctx context.Context, userID string) (string, error) {
	sub, found, err := s.store.Subscription(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("current plan: %w", err)
	}
	if !found || statusAt(sub, s.clk.Now()) == SubscriptionExpired {
		return "", nil
	}
	return sub.PlanID, nil
}

// SubscriptionView is a subscription as the app sees it (api.md §19.3).
type SubscriptionView struct {
	PlanID             string  `json:"planId"`
	Status             string  `json:"status"`
	CurrentPeriodStart string  `json:"currentPeriodStart"`
	CurrentPeriodEnd   string  `json:"currentPeriodEnd"`
	GraceEndsAt        *string `json:"graceEndsAt"`
	NextPlanID         *string `json:"nextPlanId"`
	CardLast4          string  `json:"cardLast4"`
	TestMode           bool    `json:"testMode"`
}

// Entitlements is what a plan gives that the server applies itself.
type Entitlements struct {
	RewardDiscountPercent int `json:"rewardDiscountPercent"`
	QuizRetries           int `json:"quizRetries"`
}

// Current is the body of GET /v1/me/subscription.
type Current struct {
	Subscription *SubscriptionView `json:"subscription"`
	Entitlements Entitlements      `json:"entitlements"`
}

func current(sub db.Subscription, found bool, now time.Time) Current {
	if !found {
		return Current{}
	}
	v := &SubscriptionView{
		PlanID: sub.PlanID, Status: statusAt(sub, now), CurrentPeriodStart: isoTime(sub.PeriodStart),
		CurrentPeriodEnd: isoTime(sub.PeriodEnd), CardLast4: sub.CardLast4, TestMode: sub.TestMode,
	}
	if v.Status == SubscriptionPastDue {
		g := isoTime(sub.GraceEndsAt)
		v.GraceEndsAt = &g
	}
	if sub.NextPlanID != "" && v.Status != SubscriptionExpired {
		v.NextPlanID = &sub.NextPlanID
	}
	out := Current{Subscription: v}
	if v.Status != SubscriptionExpired {
		out.Entitlements = PlanEntitlements(sub.PlanID)
	}
	return out
}

// Subscription returns the plan of userID.
func (s *Service) Subscription(ctx context.Context, userID string) (Current, error) {
	sub, found, err := s.store.Subscription(ctx, userID)
	if err != nil {
		return Current{}, err
	}
	return current(sub, found, s.clk.Now()), nil
}

// changeSubscription lets fn change the running plan of userID in one
// transaction and returns it. ErrNoSubscription when nothing runs.
func (s *Service) changeSubscription(ctx context.Context, userID string, fn func(tx *sql.Tx, sub db.Subscription, now time.Time) error) (Current, error) {
	var out Current
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		sub, found, err := db.SubscriptionTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		now := s.clk.Now()
		if !found || statusAt(sub, now) == SubscriptionExpired {
			return ErrNoSubscription
		}
		if err := fn(tx, sub, now); err != nil {
			return err
		}
		sub, found, err = db.SubscriptionTx(ctx, tx, userID)
		out = current(sub, found, now)
		return err
	})
	if err != nil {
		return Current{}, fmt.Errorf("change subscription: %w", err)
	}
	return out, nil
}

// CancelSubscription stops the renewal; the plan runs to the end of its period.
// A plan that owes its renewal ends at once, since nothing paid is left.
func (s *Service) CancelSubscription(ctx context.Context, userID string) (Current, error) {
	return s.changeSubscription(ctx, userID, func(tx *sql.Tx, sub db.Subscription, now time.Time) error {
		switch sub.Status {
		case SubscriptionActive:
			sub.Status, sub.UpdatedAt = SubscriptionCanceled, now.UnixMilli()
			sub.DueAt = sub.PeriodEnd
			return db.PutSubscriptionTx(ctx, tx, sub)
		case SubscriptionPastDue:
			return s.expireWithEvent(ctx, tx, sub, now)
		default:
			return nil // canceled already
		}
	})
}

// ResumeSubscription turns the renewal of a canceled plan on again. A test
// account that used up its renewals gets them anew.
func (s *Service) ResumeSubscription(ctx context.Context, userID string) (Current, error) {
	return s.changeSubscription(ctx, userID, func(tx *sql.Tx, sub db.Subscription, now time.Time) error {
		if sub.Status != SubscriptionCanceled {
			return nil // renews already
		}
		sub.Status, sub.UpdatedAt, sub.DueAt = SubscriptionActive, now.UnixMilli(), sub.PeriodEnd
		if sub.TestMode && sub.Renewals >= TestRenewalLimit {
			sub.Renewals = 0
		}
		return db.PutSubscriptionTx(ctx, tx, sub)
	})
}

// ChangePlan sets the plan of the next period: yearly to monthly when the year
// is over, or the running plan to drop that change.
func (s *Service) ChangePlan(ctx context.Context, userID, planID string) (Current, error) {
	if !isPlan(planID) {
		return Current{}, ErrUnknownPlan
	}
	return s.changeSubscription(ctx, userID, func(tx *sql.Tx, sub db.Subscription, now time.Time) error {
		switch planID {
		case sub.PlanID:
			sub.NextPlanID = ""
		case PlanMonthly:
			sub.NextPlanID = planID
		default:
			return ErrPaymentRequired
		}
		sub.UpdatedAt = now.UnixMilli()
		return db.PutSubscriptionTx(ctx, tx, sub)
	})
}
