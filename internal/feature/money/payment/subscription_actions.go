package payment

// User xem, hủy, bật lại hoặc đổi gói của mình (api.md §19.3).

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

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

// CurrentSubscription is the body of GET /v1/payments/subscription.
type CurrentSubscription struct {
	Subscription *SubscriptionView `json:"subscription"`
	Entitlements Entitlements      `json:"entitlements"`
}

func current(sub db.Subscription, found bool, now time.Time) CurrentSubscription {
	if !found {
		return CurrentSubscription{}
	}
	v := &SubscriptionView{
		PlanID: sub.PlanID, Status: statusAt(sub, now), CurrentPeriodStart: text.ISOMillis(sub.PeriodStart),
		CurrentPeriodEnd: text.ISOMillis(sub.PeriodEnd), CardLast4: sub.CardLast4, TestMode: sub.TestMode,
	}
	if v.Status == SubscriptionPastDue {
		g := text.ISOMillis(sub.GraceEndsAt)
		v.GraceEndsAt = &g
	}
	if sub.NextPlanID != "" && v.Status != SubscriptionExpired {
		v.NextPlanID = &sub.NextPlanID
	}
	out := CurrentSubscription{Subscription: v}
	if v.Status != SubscriptionExpired {
		out.Entitlements = PlanEntitlements(sub.PlanID)
	}
	return out
}

// Subscription returns the plan of userID.
func (s *Service) Subscription(ctx context.Context, userID string) (CurrentSubscription, error) {
	sub, found, err := s.store.Subscription(ctx, userID)
	if err != nil {
		return CurrentSubscription{}, err
	}
	return current(sub, found, s.clk.Now()), nil
}

// changeSubscription lets fn change the running plan of userID in one
// transaction and returns it. ErrNoSubscription when nothing runs.
func (s *Service) changeSubscription(ctx context.Context, userID string, fn func(tx *sql.Tx, sub db.Subscription, now time.Time) error) (CurrentSubscription, error) {
	var out CurrentSubscription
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
		return CurrentSubscription{}, fmt.Errorf("change subscription: %w", err)
	}
	return out, nil
}

// CancelSubscription stops the renewal; the plan runs to the end of its period.
// A plan that owes its renewal ends at once, since nothing paid is left.
func (s *Service) CancelSubscription(ctx context.Context, userID string) (CurrentSubscription, error) {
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
func (s *Service) ResumeSubscription(ctx context.Context, userID string) (CurrentSubscription, error) {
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
func (s *Service) ChangePlan(ctx context.Context, userID, planID string) (CurrentSubscription, error) {
	if !isPlan(planID) {
		return CurrentSubscription{}, ErrUnknownPlan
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
