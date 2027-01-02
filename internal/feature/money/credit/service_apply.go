package credit

// Ghi sổ: mọi thay đổi số dư đi qua Apply.

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// InsufficientError refuses spending more than the balance (api.md §7 insufficient_credit).
type InsufficientError struct {
	Balance  int64
	Required int64
}

func (e *InsufficientError) Error() string {
	return fmt.Sprintf("credit: insufficient credit: balance %d, required %d", e.Balance, e.Required)
}

// Change is one request to add (positive) or spend (negative) credit.
type Change struct {
	UserID string
	Amount int64
	Reason string
	Key    string // idempotency key, unique per user
	Note   string // admin adjustments only
	Actor  string // admin username
}

// Result is what Apply did. With Duplicate, Entry is the one written the first
// time the key was used.
type Result struct {
	Entry     db.CreditEntry
	Duplicate bool
}

// EnsureAccount returns the account of userID inside tx, creating it with the
// welcome gift when this is the first time anything touches their credit.
func (s *Service) EnsureAccount(ctx context.Context, tx *sql.Tx, userID string) (db.CreditAccount, error) {
	a, ok, err := db.CreditAccountTx(ctx, tx, userID)
	if err != nil || ok {
		return a, err
	}
	exists, err := db.UserExistsTx(ctx, tx, userID)
	if err != nil {
		return db.CreditAccount{}, err
	}
	if !exists {
		return db.CreditAccount{}, ErrUnknownUser
	}
	a = db.CreditAccount{Balance: s.welcome, UpdatedAt: s.clk.Now().UnixMilli()}
	created, err := db.InsertCreditAccountTx(ctx, tx, userID, a)
	if err != nil {
		return db.CreditAccount{}, err
	}
	if !created || s.welcome == 0 { // an entry never has amount 0
		return a, nil
	}
	if _, err := db.InsertCreditEntryTx(ctx, tx, userID, db.CreditEntry{
		Amount: s.welcome, BalanceAfter: s.welcome, Reason: ReasonWelcome, IdempotencyKey: welcomeKey, CreatedAt: a.UpdatedAt,
	}); err != nil {
		return db.CreditAccount{}, err
	}
	return a, nil
}

// Apply records c inside the caller's transaction, so the action that earns or
// costs the credit commits or rolls back with it. Inside tx only tx may touch
// the database (see db.InTx).
//
//   - A key already used by this user returns the earlier entry (Duplicate).
//   - Spending more than the balance returns *InsufficientError and writes
//     nothing, whether the caller then commits or not.
//   - The welcome gift comes first when the user has no account yet.
func (s *Service) Apply(ctx context.Context, tx *sql.Tx, c Change) (Result, error) {
	if c.Amount == 0 || c.Reason == "" || c.Key == "" || c.UserID == "" {
		return Result{}, ErrInvalidChange
	}
	old, found, err := db.CreditEntryByKeyTx(ctx, tx, c.UserID, c.Key)
	if err != nil {
		return Result{}, err
	}
	if found {
		return Result{Entry: old, Duplicate: true}, nil
	}
	// Check the balance before anything is written, the welcome gift included.
	a, ok, err := db.CreditAccountTx(ctx, tx, c.UserID)
	if err != nil {
		return Result{}, err
	}
	if !ok {
		a.Balance = s.welcome
	}
	if c.Amount < 0 && a.Balance+c.Amount < 0 {
		return Result{}, &InsufficientError{Balance: a.Balance, Required: -c.Amount}
	}
	if _, err := s.EnsureAccount(ctx, tx, c.UserID); err != nil {
		return Result{}, err
	}
	// The key may be "welcome" itself, just written by EnsureAccount.
	if c.Key == welcomeKey {
		e, _, err := db.CreditEntryByKeyTx(ctx, tx, c.UserID, c.Key)
		return Result{Entry: e, Duplicate: true}, err
	}
	e := db.CreditEntry{
		Amount: c.Amount, Reason: c.Reason, IdempotencyKey: c.Key,
		Note: c.Note, Actor: c.Actor, CreatedAt: s.clk.Now().UnixMilli(),
	}
	if e.BalanceAfter, err = db.AddCreditBalanceTx(ctx, tx, c.UserID, c.Amount, e.CreatedAt); err != nil {
		return Result{}, err
	}
	if e.ID, err = db.InsertCreditEntryTx(ctx, tx, c.UserID, e); err != nil {
		return Result{}, err
	}
	return Result{Entry: e}, nil
}
