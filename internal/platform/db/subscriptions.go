package db

// Gói subscription (giả lập) và tài khoản test. Luật nghiệp vụ ở internal/feature/money/payment. Giống thanh toán:
// mọi lần ghi nhận *sql.Tx của người gọi, để thu tiền, đổi gói, lịch sử và sự kiện cùng commit hoặc cùng bỏ.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Subscription is the plan of one account (one row per account).
type Subscription struct {
	UserID      string
	ID          string // of this run of a plan
	PlanID      string // of the running period
	NextPlanID  string // "" = the same plan goes on
	Status      string
	AnchorAt    int64 // epoch millis
	AnchorIndex int64
	PeriodNo    int64
	PeriodStart int64 // epoch millis
	PeriodEnd   int64 // epoch millis
	GraceEndsAt int64 // epoch millis, 0 = none
	DueAt       int64 // epoch millis
	Attempts    int64
	Renewals    int64
	TestMode    bool
	CardID      int64
	CardLast4   string
	OrderRef    string // of the running period
	CreatedAt   int64  // epoch millis
	UpdatedAt   int64  // epoch millis
}

// SubscriptionPeriod is one paid period.
type SubscriptionPeriod struct {
	UserID         string
	SubscriptionID string
	PeriodNo       int64
	PlanID         string
	StartsAt       int64 // epoch millis
	EndsAt         int64 // epoch millis
	TestMode       bool
	OrderRef       string
	CreatedAt      int64 // epoch millis
}

// AdminSubscription is a subscription as /admin lists it.
type AdminSubscription struct {
	Subscription
	Email       string
	TestAccount bool // marked now; TestMode is of the running period
}

// TestAccount is an account marked for short periods.
type TestAccount struct {
	UserID    string
	Email     string
	MarkedBy  string
	CreatedAt int64 // epoch millis
}

// SubscriptionFilter narrows the list of /admin; the zero value lists all.
type SubscriptionFilter struct {
	Status   string
	PlanID   string
	TestOnly bool // accounts marked as test now
}

func subscription(r sqlc.Subscription) Subscription {
	return Subscription{
		UserID: r.UserID, ID: r.ID, PlanID: r.PlanID, NextPlanID: r.NextPlanID, Status: r.Status, AnchorAt: r.AnchorAt,
		AnchorIndex: r.AnchorIndex, PeriodNo: r.PeriodNo, PeriodStart: r.PeriodStart, PeriodEnd: r.PeriodEnd,
		GraceEndsAt: r.GraceEndsAt, DueAt: r.DueAt, Attempts: r.Attempts, Renewals: r.Renewals, TestMode: r.TestMode != 0,
		CardID: r.CardID, CardLast4: r.CardLast4, OrderRef: r.OrderRef, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func oneSubscription(r sqlc.Subscription, err error) (Subscription, bool, error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Subscription{}, false, nil
	case err != nil:
		return Subscription{}, false, fmt.Errorf("get subscription: %w", err)
	}
	return subscription(r), true, nil
}

// Subscription reads the plan of a user; false when they never had one.
func (d *DB) Subscription(ctx context.Context, userID string) (Subscription, bool, error) {
	return oneSubscription(d.ReadQ.GetSubscription(ctx, userID))
}

// SubscriptionTx is Subscription inside tx.
func SubscriptionTx(ctx context.Context, tx *sql.Tx, userID string) (Subscription, bool, error) {
	return oneSubscription(sqlc.New(tx).GetSubscription(ctx, userID))
}

// PutSubscriptionTx stores the plan of s.UserID, replacing the one before.
func PutSubscriptionTx(ctx context.Context, tx *sql.Tx, s Subscription) error {
	err := sqlc.New(tx).PutSubscription(ctx, sqlc.PutSubscriptionParams{
		UserID: s.UserID, ID: s.ID, PlanID: s.PlanID, NextPlanID: s.NextPlanID, Status: s.Status, AnchorAt: s.AnchorAt,
		AnchorIndex: s.AnchorIndex, PeriodNo: s.PeriodNo, PeriodStart: s.PeriodStart, PeriodEnd: s.PeriodEnd,
		GraceEndsAt: s.GraceEndsAt, DueAt: s.DueAt, Attempts: s.Attempts, Renewals: s.Renewals, TestMode: boolToInt(s.TestMode),
		CardID: s.CardID, CardLast4: s.CardLast4, OrderRef: s.OrderRef, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	})
	if err != nil {
		return fmt.Errorf("store subscription: %w", err)
	}
	return nil
}

// DueSubscriptions returns the users whose plan the job has to look at, the
// longest waiting first.
func (d *DB) DueSubscriptions(ctx context.Context, nowMillis int64, limit int) ([]string, error) {
	ids, err := d.ReadQ.DueSubscriptions(ctx, sqlc.DueSubscriptionsParams{DueAt: nowMillis, RowLimit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("list due subscriptions: %w", err)
	}
	return ids, nil
}

// PostponeSubscription makes the job look at a plan again only at atMillis.
func (d *DB) PostponeSubscription(ctx context.Context, userID string, atMillis int64) error {
	if err := d.WriteQ.PostponeSubscription(ctx, sqlc.PostponeSubscriptionParams{DueAt: atMillis, UserID: userID}); err != nil {
		return fmt.Errorf("postpone subscription: %w", err)
	}
	return nil
}

// InsertSubscriptionPeriodTx records a paid period. A second one with the same
// number or order is refused by the database.
func InsertSubscriptionPeriodTx(ctx context.Context, tx *sql.Tx, p SubscriptionPeriod) error {
	err := sqlc.New(tx).InsertSubscriptionPeriod(ctx, sqlc.InsertSubscriptionPeriodParams{
		UserID: p.UserID, SubscriptionID: p.SubscriptionID, PeriodNo: p.PeriodNo, PlanID: p.PlanID, StartsAt: p.StartsAt,
		EndsAt: p.EndsAt, TestMode: boolToInt(p.TestMode), OrderRef: p.OrderRef, CreatedAt: p.CreatedAt,
	})
	if err != nil {
		return fmt.Errorf("insert subscription period: %w", err)
	}
	return nil
}

// SubscriptionPeriods returns up to limit paid periods of a user, newest first.
func (d *DB) SubscriptionPeriods(ctx context.Context, userID string, limit int) ([]SubscriptionPeriod, error) {
	rows, err := d.ReadQ.ListSubscriptionPeriods(ctx, sqlc.ListSubscriptionPeriodsParams{UserID: userID, RowLimit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("list subscription periods: %w", err)
	}
	out := make([]SubscriptionPeriod, len(rows))
	for i, r := range rows {
		out[i] = SubscriptionPeriod{
			UserID: r.UserID, SubscriptionID: r.SubscriptionID, PeriodNo: r.PeriodNo, PlanID: r.PlanID, StartsAt: r.StartsAt,
			EndsAt: r.EndsAt, TestMode: r.TestMode != 0, OrderRef: r.OrderRef, CreatedAt: r.CreatedAt,
		}
	}
	return out, nil
}

// TestAccount reports whether a user is marked as test.
func (d *DB) TestAccount(ctx context.Context, userID string) (bool, error) {
	return isTestAccount(d.ReadQ.GetTestAccount(ctx, userID))
}

// TestAccountTx is TestAccount inside tx.
func TestAccountTx(ctx context.Context, tx *sql.Tx, userID string) (bool, error) {
	return isTestAccount(sqlc.New(tx).GetTestAccount(ctx, userID))
}

func isTestAccount(_ sqlc.TestAccount, err error) (bool, error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("get test account: %w", err)
	}
	return true, nil
}

// SetTestAccountTx marks or unmarks an account; changed is false when it
// already was so.
func SetTestAccountTx(ctx context.Context, tx *sql.Tx, userID string, on bool, actor string, atMillis int64) (changed bool, err error) {
	q := sqlc.New(tx)
	var n int64
	if on {
		n, err = q.AddTestAccount(ctx, sqlc.AddTestAccountParams{UserID: userID, MarkedBy: actor, CreatedAt: atMillis})
	} else {
		n, err = q.RemoveTestAccount(ctx, userID)
	}
	if err != nil {
		return false, fmt.Errorf("set test account: %w", err)
	}
	return n > 0, nil
}

// TestAccounts returns up to limit marked accounts, the last marked first.
func (d *DB) TestAccounts(ctx context.Context, limit int) ([]TestAccount, error) {
	rows, err := d.ReadQ.ListTestAccounts(ctx, int64(limit))
	if err != nil {
		return nil, fmt.Errorf("list test accounts: %w", err)
	}
	out := make([]TestAccount, len(rows))
	for i, r := range rows {
		a := r.TestAccount
		out[i] = TestAccount{UserID: a.UserID, Email: r.Email, MarkedBy: a.MarkedBy, CreatedAt: a.CreatedAt}
	}
	return out, nil
}

// AdminSubscriptions returns one page of the plans of every account, the last
// started first, and how many match.
func (d *DB) AdminSubscriptions(ctx context.Context, f SubscriptionFilter, limit, offset int) ([]AdminSubscription, int64, error) {
	rows, err := d.ReadQ.AdminListSubscriptions(ctx, sqlc.AdminListSubscriptionsParams{
		Status: f.Status, PlanID: f.PlanID, TestOnly: boolToInt(f.TestOnly), RowLimit: int64(limit), RowOffset: int64(offset),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list subscriptions: %w", err)
	}
	total, err := d.ReadQ.AdminCountSubscriptions(ctx, sqlc.AdminCountSubscriptionsParams{
		Status: f.Status, PlanID: f.PlanID, TestOnly: boolToInt(f.TestOnly),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("count subscriptions: %w", err)
	}
	out := make([]AdminSubscription, len(rows))
	for i, r := range rows {
		out[i] = AdminSubscription{Subscription: subscription(r.Subscription), Email: r.Email, TestAccount: r.TestAccount}
	}
	return out, total, nil
}
