package payment

// Lịch sử giao dịch và hoàn tiền.
//
// Hoàn tiền là một transaction duy nhất: đọc lại dòng gốc, thu lại thứ đã bán (credit, hoặc gói), trả tiền về đúng thẻ
// đã trả (Gateway.Refund), ghi một dòng "refund" số âm. Dòng cũ không bao giờ bị sửa. DB chỉ có một kết nối
// ghi và chỉ cho một dòng refund thành công mỗi đơn, nên bấm hai lần hay song song cũng chỉ hoàn một lần.
//
// Gói: hoàn kỳ đang chạy thì gói hết ngay; hoàn một kỳ cũ chỉ trả tiền, gói giữ nguyên.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Types of product a history can be narrowed to (api.md §19.4).
const (
	HistoryTopUp        = "topup"
	HistorySubscription = "subscription"
)

const refundKeyPrefix = "refund:" // + id of the refunded line (docs/design.md §13.3)

var (
	// ErrTransactionNotFound means there is no such line in the history.
	ErrTransactionNotFound = errors.New("payment: transaction not found")
	// ErrNotRefundable means the line is not a successful charge of something
	// that can be taken back.
	ErrNotRefundable = errors.New("payment: transaction can not be refunded")
	// ErrAccountGone means the account was deleted, so what it bought can not
	// be taken back.
	ErrAccountGone = errors.New("payment: account was deleted")
)

// RefundBlock says why the line t can never be refunded; nil = it can, unless
// its order already is, or the account no longer has what it bought.
func RefundBlock(t db.PaymentTransaction) error {
	switch {
	case t.Status != TransactionSucceeded:
		return ErrNotRefundable
	case t.Kind != KindTopUpPurchase && t.Kind != KindSubscriptionPurchase && t.Kind != KindSubscriptionRenewal:
		return ErrNotRefundable
	case t.UserID == "":
		return ErrAccountGone
	}
	return nil
}

// History returns one page of the transactions of userID, newest first, and
// the Seq to continue from (0 = no more). productType keeps the lines of one
// type of product, refunds included; "" = all.
func (s *Service) History(ctx context.Context, userID, productType string, before int64, limit int) ([]db.PaymentTransaction, int64, error) {
	rows, err := s.store.PaymentTransactions(ctx, userID, productType, before, limit+1) // one more tells whether there is a next page
	if err != nil {
		return nil, 0, fmt.Errorf("transaction history: %w", err)
	}
	if len(rows) <= limit {
		return rows, 0, nil
	}
	return rows[:limit], rows[limit-1].Seq, nil
}

// Transactions is History over every account, for /admin; userID and status
// filter when not "".
func (s *Service) Transactions(ctx context.Context, userID, status string, before int64, limit int) ([]db.AdminTransaction, int64, error) {
	rows, err := s.store.AdminPaymentTransactions(ctx, userID, status, before, limit+1)
	if err != nil {
		return nil, 0, fmt.Errorf("all transactions: %w", err)
	}
	if len(rows) <= limit {
		return rows, 0, nil
	}
	return rows[:limit], rows[limit-1].Seq, nil
}

// TransactionDetail is one line with the rest of its order.
type TransactionDetail struct {
	Line db.AdminTransaction
	// Charge and Refund are the successful lines of the order, nil when there
	// is none.
	Charge, Refund *db.PaymentTransaction
	// EndsPlan: Line paid the period that runs now, so refunding it ends the plan.
	EndsPlan bool
}

// Refunded reports whether Line is a charge whose money was given back.
func (d TransactionDetail) Refunded() bool {
	return d.Refund != nil && d.Charge != nil && d.Charge.ID == d.Line.ID
}

// Transaction reads one line; ErrTransactionNotFound.
func (s *Service) Transaction(ctx context.Context, id string) (TransactionDetail, error) {
	line, ok, err := s.store.PaymentTransaction(ctx, id)
	if err != nil {
		return TransactionDetail{}, err
	}
	if !ok {
		return TransactionDetail{}, ErrTransactionNotFound
	}
	rows, err := s.store.OrderTransactions(ctx, line.OrderRef)
	if err != nil {
		return TransactionDetail{}, err
	}
	d := TransactionDetail{Line: line}
	for i := range rows {
		if rows[i].Kind == KindRefund {
			d.Refund = &rows[i]
		} else {
			d.Charge = &rows[i]
		}
	}
	d.Line.Refunded = d.Refunded()
	if RefundBlock(line.PaymentTransaction) == nil && line.Kind != KindTopUpPurchase {
		sub, found, err := s.store.Subscription(ctx, line.UserID)
		if err != nil {
			return TransactionDetail{}, err
		}
		d.EndsPlan = found && sub.OrderRef == line.OrderRef && statusAt(sub, s.clk.Now()) != SubscriptionExpired
	}
	return d, nil
}

// Refunded is what Refund did.
type Refunded struct {
	Line      db.PaymentTransaction // the "refund" line of the history
	Duplicate bool                  // the order had been refunded before: nothing was done now
}

// Refund gives the whole amount of the successful charge id back to the card
// that paid and takes back what it bought, once per order. A refused refund
// changes nothing: ErrTransactionNotFound, ErrNotRefundable, ErrAccountGone,
// *credit.InsufficientError.
func (s *Service) Refund(ctx context.Context, id, actor, requestID string) (Refunded, error) {
	lineID, err := uuid.NewV7()
	if err != nil {
		return Refunded{}, fmt.Errorf("generate transaction id: %w", err)
	}
	var out Refunded
	err = s.store.InTx(ctx, func(tx *sql.Tx) error {
		t, ok, err := db.PaymentTransactionTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if !ok {
			return ErrTransactionNotFound
		}
		if t.Status != TransactionSucceeded || t.Kind == KindRefund {
			return ErrNotRefundable
		}
		lines, err := db.OrderTransactionsTx(ctx, tx, t.OrderRef)
		if err != nil {
			return err
		}
		for _, l := range lines {
			if l.Kind == KindRefund {
				out = Refunded{Line: l, Duplicate: true}
				return nil
			}
		}
		if err := RefundBlock(t); err != nil {
			return err
		}
		if err := s.takeBack(ctx, tx, t, actor); err != nil {
			return err
		}
		money, err := s.gateway.Refund(ctx, tx, t.OrderRef)
		if err != nil {
			return fmt.Errorf("give money back: %w", err)
		}
		// The card and the history are written together, so they never disagree.
		if money.Duplicate || money.Amount != t.AmountVND {
			return fmt.Errorf("card history of %s does not match the transaction", t.OrderRef)
		}
		out.Line = db.PaymentTransaction{
			ID: lineID.String(), UserID: t.UserID, Kind: KindRefund, ProductID: t.ProductID, AmountVND: -t.AmountVND,
			Status: TransactionSucceeded, CardID: money.Card.ID, CardLast4: money.Card.Last4, Credits: -t.Credits,
			PeriodStart: t.PeriodStart, PeriodEnd: t.PeriodEnd, OrderRef: t.OrderRef, CreatedAt: s.clk.Now().UnixMilli(),
		}
		return db.InsertPaymentTransactionTx(ctx, tx, out.Line)
	})
	if err != nil {
		return Refunded{}, fmt.Errorf("refund: %w", err)
	}
	if !out.Duplicate {
		s.log.LogAttrs(ctx, slog.LevelInfo, "payment refunded",
			slog.String("requestId", requestID), slog.String("actor", actor), slog.String("userId", out.Line.UserID),
			slog.String("transactionId", id), slog.String("refundId", out.Line.ID), slog.Int64("amount", out.Line.AmountVND))
	}
	return out, nil
}

// takeBack undoes what the charge t bought, inside tx.
func (s *Service) takeBack(ctx context.Context, tx *sql.Tx, t db.PaymentTransaction, actor string) error {
	switch t.Kind {
	case KindTopUpPurchase:
		_, err := s.credits.Apply(ctx, tx, credit.Change{
			UserID: t.UserID, Amount: -t.Credits, Reason: credit.ReasonRefund, Key: refundKeyPrefix + t.ID,
			Note: "Refund of transaction " + t.ID, Actor: actor,
		})
		if err != nil {
			return fmt.Errorf("take credit back: %w", err)
		}
		return nil
	case KindSubscriptionPurchase, KindSubscriptionRenewal:
		sub, found, err := db.SubscriptionTx(ctx, tx, t.UserID)
		if err != nil {
			return err
		}
		if found && sub.OrderRef == t.OrderRef && sub.Status != SubscriptionExpired {
			return expire(ctx, tx, sub, s.clk.Now()) // no event for a refund (api.md §19.4)
		}
		return nil // an older period: the money goes back, the plan stays
	default:
		return ErrNotRefundable
	}
}
