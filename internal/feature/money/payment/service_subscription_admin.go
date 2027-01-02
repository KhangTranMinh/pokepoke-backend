package payment

// Phần của người vận hành (/admin/money/subscriptions): xem gói và đánh dấu tài khoản test.

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const (
	testAccountsShown = 100
	periodsShown      = 20
)

// Subscriptions returns one page of the plans of every account and how many
// match.
func (s *Service) Subscriptions(ctx context.Context, f db.SubscriptionFilter, limit, offset int) ([]db.AdminSubscription, int64, error) {
	rows, total, err := s.store.AdminSubscriptions(ctx, f, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("all subscriptions: %w", err)
	}
	now := s.clk.Now()
	for i := range rows {
		rows[i].Status = statusAt(rows[i].Subscription, now)
	}
	return rows, total, nil
}

// TestAccounts lists the accounts marked as test.
func (s *Service) TestAccounts(ctx context.Context) ([]db.TestAccount, error) {
	return s.store.TestAccounts(ctx, testAccountsShown)
}

// AccountPlan is what /admin shows of one account.
type AccountPlan struct {
	TestAccount bool
	Found       bool // it had a plan once
	Sub         db.Subscription
	Periods     []db.SubscriptionPeriod // newest first
}

// AccountPlan reads the plan, the last periods and the test mark of a user.
func (s *Service) AccountPlan(ctx context.Context, userID string) (AccountPlan, error) {
	var out AccountPlan
	var err error
	if out.TestAccount, err = s.store.TestAccount(ctx, userID); err != nil {
		return AccountPlan{}, err
	}
	if out.Sub, out.Found, err = s.store.Subscription(ctx, userID); err != nil {
		return AccountPlan{}, err
	}
	if out.Found {
		out.Sub.Status = statusAt(out.Sub, s.clk.Now())
	}
	if out.Periods, err = s.store.SubscriptionPeriods(ctx, userID, periodsShown); err != nil {
		return AccountPlan{}, err
	}
	return out, nil
}

// SetTestAccount marks or unmarks an account. The running period keeps its
// length; the periods after it, and plans bought from now on, follow the mark.
// changed is false when it already was so.
func (s *Service) SetTestAccount(ctx context.Context, userID string, on bool, actor, requestID string) (changed bool, err error) {
	err = s.store.InTx(ctx, func(tx *sql.Tx) error {
		changed, err = db.SetTestAccountTx(ctx, tx, userID, on, actor, s.clk.Now().UnixMilli())
		return err
	})
	if err != nil {
		return false, fmt.Errorf("set test account: %w", err)
	}
	if changed {
		s.log.LogAttrs(ctx, slog.LevelInfo, "test account changed", slog.String("requestId", requestID),
			slog.String("actor", actor), slog.String("userId", userID), slog.Bool("test", on))
	}
	return changed, nil
}
