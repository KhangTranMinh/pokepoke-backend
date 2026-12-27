package db

// Đọc lịch sử giao dịch (bảng payment_transactions, ghi ở payments.go). Cursor là cột seq: tăng dần, không
// trùng kể cả khi nhiều dòng cùng một mili giây.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// AdminTransaction is a line of the history as /admin shows it.
type AdminTransaction struct {
	PaymentTransaction
	Email    string // "" = the account was deleted
	Refunded bool   // the order of this line has a refund
}

func paymentTransaction(r sqlc.PaymentTransaction) PaymentTransaction {
	return PaymentTransaction{
		Seq: r.Seq, ID: r.ID, UserID: r.UserID.String, Kind: r.Kind, ProductID: r.ProductID, AmountVND: r.AmountVnd,
		Status: r.Status, FailureCode: r.FailureCode, CardID: r.CardID, CardLast4: r.CardLast4, Credits: r.Credits.Int64,
		PeriodStart: r.PeriodStart.Int64, PeriodEnd: r.PeriodEnd.Int64, OrderRef: r.OrderRef, CreatedAt: r.CreatedAt,
	}
}

func paymentTransactions(rows []sqlc.PaymentTransaction) []PaymentTransaction {
	out := make([]PaymentTransaction, len(rows))
	for i, r := range rows {
		out[i] = paymentTransaction(r)
	}
	return out
}

func beforeSeq(seq int64) int64 {
	if seq <= 0 {
		return math.MaxInt64
	}
	return seq
}

// PaymentTransactions returns up to limit lines of a user, newest first, older
// than the line before (its Seq; 0 = from the newest). productType is "" for
// everything, "topup" or "subscription", refunds included.
func (d *DB) PaymentTransactions(ctx context.Context, userID, productType string, before int64, limit int) ([]PaymentTransaction, error) {
	rows, err := d.ReadQ.ListPaymentTransactions(ctx, sqlc.ListPaymentTransactionsParams{
		UserID: sql.NullString{String: userID, Valid: true}, ProductType: productType, BeforeSeq: beforeSeq(before), RowLimit: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list payment transactions: %w", err)
	}
	return paymentTransactions(rows), nil
}

// AdminPaymentTransactions is PaymentTransactions over every account; userID
// and status filter when not "".
func (d *DB) AdminPaymentTransactions(ctx context.Context, userID, status string, before int64, limit int) ([]AdminTransaction, error) {
	rows, err := d.ReadQ.AdminListPaymentTransactions(ctx, sqlc.AdminListPaymentTransactionsParams{
		UserID: userID, Status: status, BeforeSeq: beforeSeq(before), RowLimit: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list all payment transactions: %w", err)
	}
	out := make([]AdminTransaction, len(rows))
	for i, r := range rows {
		out[i] = AdminTransaction{PaymentTransaction: paymentTransaction(r.PaymentTransaction), Email: r.Email, Refunded: r.Refunded}
	}
	return out, nil
}

// PaymentTransaction reads one line; false when there is none.
func (d *DB) PaymentTransaction(ctx context.Context, id string) (AdminTransaction, bool, error) {
	r, err := d.ReadQ.GetPaymentTransaction(ctx, id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return AdminTransaction{}, false, nil
	case err != nil:
		return AdminTransaction{}, false, fmt.Errorf("get payment transaction: %w", err)
	}
	return AdminTransaction{PaymentTransaction: paymentTransaction(r.PaymentTransaction), Email: r.Email}, true, nil
}

// PaymentTransactionTx reads one line inside tx.
func PaymentTransactionTx(ctx context.Context, tx *sql.Tx, id string) (PaymentTransaction, bool, error) {
	r, err := sqlc.New(tx).GetPaymentTransaction(ctx, id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return PaymentTransaction{}, false, nil
	case err != nil:
		return PaymentTransaction{}, false, fmt.Errorf("get payment transaction: %w", err)
	}
	return paymentTransaction(r.PaymentTransaction), true, nil
}

// OrderTransactions returns the successful lines of an order: the charge and,
// once given back, its refund.
func (d *DB) OrderTransactions(ctx context.Context, order string) ([]PaymentTransaction, error) {
	rows, err := d.ReadQ.ListSucceededPaymentTransactionsByOrder(ctx, order)
	if err != nil {
		return nil, fmt.Errorf("list transactions of an order: %w", err)
	}
	return paymentTransactions(rows), nil
}

// OrderTransactionsTx is OrderTransactions inside tx.
func OrderTransactionsTx(ctx context.Context, tx *sql.Tx, order string) ([]PaymentTransaction, error) {
	rows, err := sqlc.New(tx).ListSucceededPaymentTransactionsByOrder(ctx, order)
	if err != nil {
		return nil, fmt.Errorf("list transactions of an order: %w", err)
	}
	return paymentTransactions(rows), nil
}
