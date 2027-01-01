package payment

// Phần /admin/money/cards làm với thẻ ảo: xem, nạp tiền, đặt lại số dư.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

var (
	// ErrBalanceLimit refuses a top up beyond MaxBalance or out of 1..MaxTopUp.
	ErrBalanceLimit = errors.New("payment: amount out of bounds")
	// ErrNothingToReset means the balance already is the initial one.
	ErrNothingToReset = errors.New("payment: balance already is the initial one")
)

// Cards returns every card.
func (g *VirtualGateway) Cards(ctx context.Context) ([]db.VirtualCard, error) {
	return g.store.VirtualCards(ctx)
}

// Card returns one card; false when there is none.
func (g *VirtualGateway) Card(ctx context.Context, id int64) (db.VirtualCard, bool, error) {
	return g.store.VirtualCard(ctx, id)
}

// History returns one page of a card's lines, newest first, and the id to
// continue from (0 = no more).
func (g *VirtualGateway) History(ctx context.Context, cardID, beforeID int64, limit int) ([]db.VirtualCardEntry, int64, error) {
	rows, err := g.store.VirtualCardEntries(ctx, cardID, beforeID, limit+1) // one more tells whether there is a next page
	if err != nil {
		return nil, 0, fmt.Errorf("card history: %w", err)
	}
	if len(rows) <= limit {
		return rows, 0, nil
	}
	return rows[:limit], rows[limit-1].ID, nil
}

// CardAdjustment is what a top up or a reset did.
type CardAdjustment struct {
	Amount    int64 // signed
	Balance   int64
	Duplicate bool // the form had been applied before
}

// TopUp puts amount VND on a card. nonce identifies the submitted form, so
// sending it twice adds once.
func (g *VirtualGateway) TopUp(ctx context.Context, cardID, amount int64, nonce, actor, requestID string) (CardAdjustment, error) {
	if amount < 1 || amount > MaxTopUp {
		return CardAdjustment{}, ErrBalanceLimit
	}
	return g.adjust(ctx, cardID, KindTopUp, nonce, actor, requestID, func(c db.VirtualCard) (int64, error) {
		if c.Balance+amount > MaxBalance {
			return 0, ErrBalanceLimit
		}
		return amount, nil
	})
}

// Reset brings a card back to its initial balance with a new line: nothing of
// the history is rewritten.
func (g *VirtualGateway) Reset(ctx context.Context, cardID int64, nonce, actor, requestID string) (CardAdjustment, error) {
	return g.adjust(ctx, cardID, KindReset, nonce, actor, requestID, func(c db.VirtualCard) (int64, error) {
		if c.Balance == c.InitialBalance {
			return 0, ErrNothingToReset
		}
		return c.InitialBalance - c.Balance, nil
	})
}

func (g *VirtualGateway) adjust(ctx context.Context, cardID int64, kind, nonce, actor, requestID string, amount func(db.VirtualCard) (int64, error)) (CardAdjustment, error) {
	if nonce == "" {
		return CardAdjustment{}, ErrInvalidCharge
	}
	var res CardAdjustment
	err := g.store.InTx(ctx, func(tx *sql.Tx) error {
		key := adminPrefix + nonce
		old, found, err := db.VirtualCardEntryByKeyTx(ctx, tx, key)
		if err != nil {
			return err
		}
		if found {
			res = CardAdjustment{Amount: old.Amount, Balance: old.BalanceAfter, Duplicate: true}
			return nil
		}
		card, ok, err := db.VirtualCardTx(ctx, tx, cardID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrUnknownCard
		}
		n, err := amount(card)
		if err != nil {
			return err
		}
		e, err := db.AddVirtualCardEntryTx(ctx, tx, db.VirtualCardEntry{
			CardID: cardID, Kind: kind, Status: string(StatusSucceeded), Amount: n, IdempotencyKey: key, Actor: actor,
			CreatedAt: g.clk.Now().UnixMilli(),
		})
		res = CardAdjustment{Amount: e.Amount, Balance: e.BalanceAfter}
		return err
	})
	if err != nil {
		return CardAdjustment{}, fmt.Errorf("%s card: %w", kind, err)
	}
	if !res.Duplicate {
		g.log.LogAttrs(ctx, slog.LevelInfo, "virtual card balance changed",
			slog.String("requestId", requestID), slog.String("actor", actor), slog.Int64("cardId", cardID),
			slog.String("kind", kind), slog.Int64("amount", res.Amount), slog.Int64("balance", res.Balance))
	}
	return res, nil
}
