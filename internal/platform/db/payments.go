package db

// Thanh toán (giả lập) và lịch sử giao dịch. Luật nghiệp vụ ở internal/feature/money/payment. Mọi lần ghi nhận
// *sql.Tx của người gọi (xem InTx): thanh toán, thu tiền, cộng credit và sự kiện cùng commit hoặc cùng bỏ.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Payment is one row of the payments table.
type Payment struct {
	ID             string
	UserID         string
	RequestID      string
	Kind           string
	ProductID      string
	AmountVND      int64
	Credits        int64
	Status         string
	FailureCode    string
	Notice         string
	Failures       int64
	TokenHash      string
	CardID         int64 // 0 = none
	CardLast4      string
	SubmittedAt    int64 // epoch millis
	ReadyAt        int64 // epoch millis
	ChargeKey      string
	InstallationID string
	SessionID      string
	CreatedAt      int64 // epoch millis
	ExpiresAt      int64 // epoch millis
	UpdatedAt      int64 // epoch millis
}

// PaymentTransaction is one charge or refund as the user's history shows it.
type PaymentTransaction struct {
	Seq         int64 // order of the history; set by the database
	ID          string
	UserID      string // "" = none
	Kind        string
	ProductID   string
	AmountVND   int64 // negative = refund
	Status      string
	FailureCode string
	CardID      int64
	CardLast4   string
	Credits     int64 // 0 = not a top up
	PeriodStart int64 // epoch millis, 0 = none
	PeriodEnd   int64 // epoch millis, 0 = none
	OrderRef    string
	CreatedAt   int64 // epoch millis
}

func onePayment(r sqlc.Payment, err error) (Payment, bool, error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Payment{}, false, nil
	case err != nil:
		return Payment{}, false, fmt.Errorf("get payment: %w", err)
	}
	return paymentFrom(r), true, nil
}

func paymentFrom(r sqlc.Payment) Payment {
	return Payment{
		ID: r.ID, UserID: r.UserID, RequestID: r.RequestID, Kind: r.Kind, ProductID: r.ProductID,
		AmountVND: r.AmountVnd, Credits: r.Credits, Status: r.Status, FailureCode: r.FailureCode, Notice: r.Notice,
		Failures: r.Failures, TokenHash: r.TokenHash, CardID: r.CardID.Int64, CardLast4: r.CardLast4,
		SubmittedAt: r.SubmittedAt, ReadyAt: r.ReadyAt, ChargeKey: r.ChargeKey, InstallationID: r.InstallationID,
		SessionID: r.SessionID, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, UpdatedAt: r.UpdatedAt,
	}
}

// Payment reads one payment; false when there is none.
func (d *DB) Payment(ctx context.Context, id string) (Payment, bool, error) {
	return onePayment(d.ReadQ.GetPayment(ctx, id))
}

// PaymentByTokenHash finds the payment of a page link; false when there is none.
func (d *DB) PaymentByTokenHash(ctx context.Context, hash string) (Payment, bool, error) {
	return onePayment(d.ReadQ.GetPaymentByTokenHash(ctx, hash))
}

// DuePayments returns the ids of slow charges to ask the gateway about again.
func (d *DB) DuePayments(ctx context.Context, nowMillis int64) ([]string, error) {
	ids, err := d.ReadQ.DuePayments(ctx, nowMillis)
	if err != nil {
		return nil, fmt.Errorf("list due payments: %w", err)
	}
	return ids, nil
}

// ExpirePayments closes the unpaid payments whose time is over.
func (d *DB) ExpirePayments(ctx context.Context, nowMillis int64) (int64, error) {
	n, err := d.WriteQ.ExpirePayments(ctx, nowMillis)
	if err != nil {
		return 0, fmt.Errorf("expire payments: %w", err)
	}
	return n, nil
}

// PaymentTx is Payment inside tx.
func PaymentTx(ctx context.Context, tx *sql.Tx, id string) (Payment, bool, error) {
	return onePayment(sqlc.New(tx).GetPayment(ctx, id))
}

// PaymentByRequestTx finds the payment a user made with this request id.
func PaymentByRequestTx(ctx context.Context, tx *sql.Tx, userID, requestID string) (Payment, bool, error) {
	return onePayment(sqlc.New(tx).GetPaymentByRequest(ctx, sqlc.GetPaymentByRequestParams{UserID: userID, RequestID: requestID}))
}

// OpenPaymentsTx lists the payments of a user that have no result, newest
// first. A pending one may be past its ExpiresAt.
func OpenPaymentsTx(ctx context.Context, tx *sql.Tx, userID string) ([]Payment, error) {
	rows, err := sqlc.New(tx).OpenPayments(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("open payments: %w", err)
	}
	out := make([]Payment, len(rows))
	for i, r := range rows {
		out[i] = paymentFrom(r)
	}
	return out, nil
}

// InsertPaymentTx stores a new payment.
func InsertPaymentTx(ctx context.Context, tx *sql.Tx, p Payment) error {
	err := sqlc.New(tx).InsertPayment(ctx, sqlc.InsertPaymentParams{
		ID: p.ID, UserID: p.UserID, RequestID: p.RequestID, Kind: p.Kind, ProductID: p.ProductID, AmountVnd: p.AmountVND,
		Credits: p.Credits, Status: p.Status, TokenHash: p.TokenHash, InstallationID: p.InstallationID, SessionID: p.SessionID,
		CreatedAt: p.CreatedAt, ExpiresAt: p.ExpiresAt, UpdatedAt: p.UpdatedAt,
	})
	if err != nil {
		return fmt.Errorf("insert payment: %w", err)
	}
	return nil
}

// UpdatePaymentTx stores what changes in a payment read in the same tx.
func UpdatePaymentTx(ctx context.Context, tx *sql.Tx, p Payment) error {
	err := sqlc.New(tx).UpdatePayment(ctx, sqlc.UpdatePaymentParams{
		RequestID: p.RequestID, ExpiresAt: p.ExpiresAt, Status: p.Status, FailureCode: p.FailureCode, Notice: p.Notice, Failures: p.Failures, TokenHash: p.TokenHash,
		CardID: sql.NullInt64{Int64: p.CardID, Valid: p.CardID != 0}, CardLast4: p.CardLast4,
		SubmittedAt: p.SubmittedAt, ReadyAt: p.ReadyAt, ChargeKey: p.ChargeKey, UpdatedAt: p.UpdatedAt, ID: p.ID,
	})
	if err != nil {
		return fmt.Errorf("update payment: %w", err)
	}
	return nil
}

// InsertPaymentTransactionTx adds a line to the history. A second successful
// line of one order and kind is refused by the database.
func InsertPaymentTransactionTx(ctx context.Context, tx *sql.Tx, t PaymentTransaction) error {
	optional := func(v int64) sql.NullInt64 { return sql.NullInt64{Int64: v, Valid: v != 0} }
	err := sqlc.New(tx).InsertPaymentTransaction(ctx, sqlc.InsertPaymentTransactionParams{
		ID: t.ID, UserID: sql.NullString{String: t.UserID, Valid: t.UserID != ""}, Kind: t.Kind, ProductID: t.ProductID,
		AmountVnd: t.AmountVND, Status: t.Status, FailureCode: t.FailureCode, CardID: t.CardID, CardLast4: t.CardLast4,
		Credits: optional(t.Credits), PeriodStart: optional(t.PeriodStart), PeriodEnd: optional(t.PeriodEnd),
		OrderRef: t.OrderRef, CreatedAt: t.CreatedAt,
	})
	if err != nil {
		return fmt.Errorf("insert payment transaction: %w", err)
	}
	return nil
}
