package db

// Sổ credit. Đọc đi qua pool đọc; mọi lần ghi nhận *sql.Tx của người gọi (xem InTx) để quiz, chatbot, đổi quà,
// nạp tiền gộp được "thao tác + credit" vào cùng một transaction. Luật nghiệp vụ ở internal/feature/money/credit.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// CreditAccount is the balance of one user.
type CreditAccount struct {
	Balance   int64
	UpdatedAt int64 // epoch millis
}

// CreditEntry is one change of a balance.
type CreditEntry struct {
	ID             int64
	Amount         int64 // never 0; negative = spent
	BalanceAfter   int64
	Reason         string
	IdempotencyKey string
	Note           string // admin adjustments only
	Actor          string // admin username, "" = the app
	CreatedAt      int64  // epoch millis
}

func creditEntry(r sqlc.CreditEntry) CreditEntry {
	return CreditEntry{
		ID: r.ID, Amount: r.Amount, BalanceAfter: r.BalanceAfter, Reason: r.Reason,
		IdempotencyKey: r.IdempotencyKey, Note: r.Note, Actor: r.Actor, CreatedAt: r.CreatedAt,
	}
}

func creditAccount(ctx context.Context, q *sqlc.Queries, userID string) (CreditAccount, bool, error) {
	r, err := q.GetCreditAccount(ctx, userID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return CreditAccount{}, false, nil
	case err != nil:
		return CreditAccount{}, false, fmt.Errorf("get credit account: %w", err)
	}
	return CreditAccount{Balance: r.Balance, UpdatedAt: r.UpdatedAt}, true, nil
}

// CreditAccount reads the account of a user; false when they have none yet.
func (d *DB) CreditAccount(ctx context.Context, userID string) (CreditAccount, bool, error) {
	return creditAccount(ctx, d.ReadQ, userID)
}

// CreditEntries returns up to limit entries of a user, newest first, older than
// the entry beforeID (0 = from the newest).
func (d *DB) CreditEntries(ctx context.Context, userID string, beforeID int64, limit int) ([]CreditEntry, error) {
	if beforeID <= 0 {
		beforeID = math.MaxInt64
	}
	rows, err := d.ReadQ.ListCreditEntries(ctx, sqlc.ListCreditEntriesParams{UserID: userID, BeforeID: beforeID, RowLimit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("list credit entries: %w", err)
	}
	out := make([]CreditEntry, len(rows))
	for i, r := range rows {
		out[i] = creditEntry(r)
	}
	return out, nil
}

// CreditAccountTx is CreditAccount inside tx.
func CreditAccountTx(ctx context.Context, tx *sql.Tx, userID string) (CreditAccount, bool, error) {
	return creditAccount(ctx, sqlc.New(tx), userID)
}

// UserExistsTx reports whether the account userID exists.
func UserExistsTx(ctx context.Context, tx *sql.Tx, userID string) (bool, error) {
	_, err := sqlc.New(tx).GetUser(ctx, userID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("get user: %w", err)
	}
	return true, nil
}

// InsertCreditAccountTx creates the account; false (nothing written) when the
// user already has one.
func InsertCreditAccountTx(ctx context.Context, tx *sql.Tx, userID string, a CreditAccount) (bool, error) {
	n, err := sqlc.New(tx).InsertCreditAccount(ctx, sqlc.InsertCreditAccountParams{UserID: userID, Balance: a.Balance, UpdatedAt: a.UpdatedAt})
	if err != nil {
		return false, fmt.Errorf("insert credit account: %w", err)
	}
	return n > 0, nil
}

// AddCreditBalanceTx changes the balance and returns the new one. A balance
// below 0 is refused by the database.
func AddCreditBalanceTx(ctx context.Context, tx *sql.Tx, userID string, amount, nowMillis int64) (int64, error) {
	b, err := sqlc.New(tx).AddCreditBalance(ctx, sqlc.AddCreditBalanceParams{Amount: amount, UpdatedAt: nowMillis, UserID: userID})
	if err != nil {
		return 0, fmt.Errorf("add credit balance: %w", err)
	}
	return b, nil
}

// InsertCreditEntryTx stores e and returns its id. A second entry with the
// same user and idempotency key is refused by the database.
func InsertCreditEntryTx(ctx context.Context, tx *sql.Tx, userID string, e CreditEntry) (int64, error) {
	id, err := sqlc.New(tx).InsertCreditEntry(ctx, sqlc.InsertCreditEntryParams{
		UserID: userID, Amount: e.Amount, BalanceAfter: e.BalanceAfter, Reason: e.Reason,
		IdempotencyKey: e.IdempotencyKey, Note: e.Note, Actor: e.Actor, CreatedAt: e.CreatedAt,
	})
	if err != nil {
		return 0, fmt.Errorf("insert credit entry: %w", err)
	}
	return id, nil
}

// CreditEntryByKeyTx finds the entry of an idempotency key.
func CreditEntryByKeyTx(ctx context.Context, tx *sql.Tx, userID, key string) (CreditEntry, bool, error) {
	r, err := sqlc.New(tx).GetCreditEntryByKey(ctx, sqlc.GetCreditEntryByKeyParams{UserID: userID, IdempotencyKey: key})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return CreditEntry{}, false, nil
	case err != nil:
		return CreditEntry{}, false, fmt.Errorf("get credit entry: %w", err)
	}
	return creditEntry(r), true, nil
}
