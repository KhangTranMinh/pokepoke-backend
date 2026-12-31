package db

// Thẻ ảo của cổng thanh toán giả lập (docs/design.md §13.6). Luật nghiệp vụ ở internal/feature/money/payment.
// Giống sổ credit: số dư đổi cùng transaction với một dòng trong sổ thẻ, dòng không bao giờ bị sửa.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// VirtualCard is a card of the simulated gateway. Its data is public test data,
// yet the number, CVV and code are still kept out of logs.
type VirtualCard struct {
	ID             int64
	Number         string
	Holder         string
	ExpiryMonth    int64
	ExpiryYear     int64
	CVV            string
	OTP            string // "" = never asks for a code
	Behaviour      string
	InitialBalance int64 // VND
	Balance        int64 // VND
	UpdatedAt      int64 // epoch millis
}

// Last4 is the only part of the number that may be stored elsewhere or logged.
func (c VirtualCard) Last4() string { return c.Number[max(0, len(c.Number)-4):] }

// String hides the secrets from fmt.
func (c VirtualCard) String() string { return fmt.Sprintf("card #%d", c.ID) }

// GoString hides the secrets from fmt's %#v.
func (c VirtualCard) GoString() string { return c.String() }

// LogValue hides the secrets from slog.
func (c VirtualCard) LogValue() slog.Value { return slog.StringValue(c.String()) }

// VirtualCardEntry is one line of a card's history.
type VirtualCardEntry struct {
	ID             int64
	CardID         int64
	UserID         string // "" = none, or the account was deleted
	Email          string // filled by VirtualCardEntries only
	Kind           string
	Status         string
	FailureCode    string
	Amount         int64 // VND; + into the card, - out of it, 0 = declined
	Requested      int64 // VND asked for by a charge
	BalanceAfter   int64
	OrderRef       string // "" = not a payment
	IdempotencyKey string
	Product        string
	Renewal        bool
	Actor          string
	CreatedAt      int64 // epoch millis
}

func virtualCard(r sqlc.VirtualCard) VirtualCard {
	return VirtualCard{
		ID: r.ID, Number: r.Number, Holder: r.Holder, ExpiryMonth: r.ExpiryMonth, ExpiryYear: r.ExpiryYear,
		CVV: r.Cvv, OTP: r.Otp, Behaviour: r.Behaviour, InitialBalance: r.InitialBalance, Balance: r.Balance, UpdatedAt: r.UpdatedAt,
	}
}

func virtualCardEntry(r sqlc.VirtualCardEntry) VirtualCardEntry {
	return VirtualCardEntry{
		ID: r.ID, CardID: r.CardID, UserID: r.UserID.String, Kind: r.Kind, Status: r.Status, FailureCode: r.FailureCode,
		Amount: r.Amount, Requested: r.Requested, BalanceAfter: r.BalanceAfter, OrderRef: r.OrderRef.String,
		IdempotencyKey: r.IdempotencyKey, Product: r.Product, Renewal: r.Renewal != 0, Actor: r.Actor, CreatedAt: r.CreatedAt,
	}
}

func oneVirtualCard(r sqlc.VirtualCard, err error) (VirtualCard, bool, error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return VirtualCard{}, false, nil
	case err != nil:
		return VirtualCard{}, false, fmt.Errorf("get virtual card: %w", err)
	}
	return virtualCard(r), true, nil
}

// VirtualCards returns every card.
func (d *DB) VirtualCards(ctx context.Context) ([]VirtualCard, error) {
	rows, err := d.ReadQ.ListVirtualCards(ctx)
	if err != nil {
		return nil, fmt.Errorf("list virtual cards: %w", err)
	}
	out := make([]VirtualCard, len(rows))
	for i, r := range rows {
		out[i] = virtualCard(r)
	}
	return out, nil
}

// VirtualCard reads one card; false when there is none.
func (d *DB) VirtualCard(ctx context.Context, id int64) (VirtualCard, bool, error) {
	return oneVirtualCard(d.ReadQ.GetVirtualCard(ctx, id))
}

// VirtualCardByNumber finds a card by its number; false when there is none.
func (d *DB) VirtualCardByNumber(ctx context.Context, number string) (VirtualCard, bool, error) {
	return oneVirtualCard(d.ReadQ.GetVirtualCardByNumber(ctx, number))
}

// VirtualCardEntries returns up to limit lines of a card, newest first, older
// than the line beforeID (0 = from the newest).
func (d *DB) VirtualCardEntries(ctx context.Context, cardID, beforeID int64, limit int) ([]VirtualCardEntry, error) {
	if beforeID <= 0 {
		beforeID = math.MaxInt64
	}
	rows, err := d.ReadQ.ListVirtualCardEntries(ctx, sqlc.ListVirtualCardEntriesParams{CardID: cardID, BeforeID: beforeID, RowLimit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("list virtual card entries: %w", err)
	}
	out := make([]VirtualCardEntry, len(rows))
	for i, r := range rows {
		out[i] = virtualCardEntry(r.VirtualCardEntry)
		out[i].Email = r.Email
	}
	return out, nil
}

// VirtualCardTx is VirtualCard inside tx.
func VirtualCardTx(ctx context.Context, tx *sql.Tx, id int64) (VirtualCard, bool, error) {
	return oneVirtualCard(sqlc.New(tx).GetVirtualCard(ctx, id))
}

func oneVirtualCardEntry(r sqlc.VirtualCardEntry, err error) (VirtualCardEntry, bool, error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return VirtualCardEntry{}, false, nil
	case err != nil:
		return VirtualCardEntry{}, false, fmt.Errorf("get virtual card entry: %w", err)
	}
	return virtualCardEntry(r), true, nil
}

// VirtualCardEntryByKeyTx finds the line of an idempotency key.
func VirtualCardEntryByKeyTx(ctx context.Context, tx *sql.Tx, key string) (VirtualCardEntry, bool, error) {
	return oneVirtualCardEntry(sqlc.New(tx).GetVirtualCardEntryByKey(ctx, key))
}

// SucceededVirtualCardEntryTx finds the successful line of one kind of an order.
func SucceededVirtualCardEntryTx(ctx context.Context, tx *sql.Tx, orderRef, kind string) (VirtualCardEntry, bool, error) {
	return oneVirtualCardEntry(sqlc.New(tx).GetSucceededVirtualCardEntry(ctx, sqlc.GetSucceededVirtualCardEntryParams{
		OrderRef: sql.NullString{String: orderRef, Valid: true}, Kind: kind,
	}))
}

// AddVirtualCardEntryTx moves e.Amount on the card and stores the line, with
// BalanceAfter filled in. A balance below 0, a used key and a second payment or
// refund of one order are refused by the database.
func AddVirtualCardEntryTx(ctx context.Context, tx *sql.Tx, e VirtualCardEntry) (VirtualCardEntry, error) {
	q := sqlc.New(tx)
	b, err := q.AddVirtualCardBalance(ctx, sqlc.AddVirtualCardBalanceParams{Amount: e.Amount, UpdatedAt: e.CreatedAt, ID: e.CardID})
	if err != nil {
		return VirtualCardEntry{}, fmt.Errorf("add virtual card balance: %w", err)
	}
	e.BalanceAfter = b
	var renewal int64
	if e.Renewal {
		renewal = 1
	}
	e.ID, err = q.InsertVirtualCardEntry(ctx, sqlc.InsertVirtualCardEntryParams{
		CardID: e.CardID, UserID: sql.NullString{String: e.UserID, Valid: e.UserID != ""}, Kind: e.Kind, Status: e.Status,
		FailureCode: e.FailureCode, Amount: e.Amount, Requested: e.Requested, BalanceAfter: e.BalanceAfter,
		OrderRef: sql.NullString{String: e.OrderRef, Valid: e.OrderRef != ""}, IdempotencyKey: e.IdempotencyKey,
		Product: e.Product, Renewal: renewal, Actor: e.Actor, CreatedAt: e.CreatedAt,
	})
	if err != nil {
		return VirtualCardEntry{}, fmt.Errorf("insert virtual card entry: %w", err)
	}
	return e, nil
}
