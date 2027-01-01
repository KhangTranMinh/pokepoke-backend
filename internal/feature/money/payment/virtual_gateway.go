package payment

// Cổng giả lập: 8 thẻ ảo, mỗi thẻ một kiểu kết quả. Số dư thẻ luôn bằng tổng các dòng trong sổ thẻ.
// Chống trùng: mã của lần thử (idempotency key) và mã đơn (order), cả hai có ràng buộc duy nhất trong DB.

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Behaviour is how a virtual card answers (idea-payments.md).
type Behaviour string

// Behaviours of the virtual cards.
const (
	BehaviourSuccess         Behaviour = "success" // pays while the balance lasts
	BehaviourDeclined        Behaviour = "declined"
	BehaviourExpired         Behaviour = "expired"
	BehaviourOTP             Behaviour = "otp"
	BehaviourSlow            Behaviour = "slow"
	BehaviourRenewalDeclined Behaviour = "renewal_declined"
)

// Kinds of a history line.
const (
	KindOpening = "opening"
	KindCharge  = "charge"
	KindRefund  = "refund"
	KindTopUp   = "top_up"
	KindReset   = "reset"
)

const (
	// SlowDelay is how long the slow card takes.
	SlowDelay = 10 * time.Second
	// TestPrefix starts every number that is accepted at all.
	TestPrefix = "9999"
	// MaxTopUp is the most one operator top up adds, in VND.
	MaxTopUp = 100_000_000
	// MaxBalance is the most a top up can bring a card to, in VND.
	MaxBalance = 1_000_000_000

	numberLength = 16
	// Prefixes of the stored keys, so that callers, refunds and the operator
	// never collide.
	chargePrefix = "charge:"
	refundPrefix = "refund:"
	adminPrefix  = "admin:" // + nonce of the form
)

var (
	// ErrBalanceLimit refuses a top up beyond MaxBalance or out of 1..MaxTopUp.
	ErrBalanceLimit = errors.New("payment: amount out of bounds")
	// ErrNothingToReset means the balance already is the initial one.
	ErrNothingToReset = errors.New("payment: balance already is the initial one")
)

// CardStore is the persistence the gateway needs (implemented by *db.DB).
type CardStore interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	VirtualCards(ctx context.Context) ([]db.VirtualCard, error)
	VirtualCard(ctx context.Context, id int64) (db.VirtualCard, bool, error)
	VirtualCardByNumber(ctx context.Context, number string) (db.VirtualCard, bool, error)
	VirtualCardEntries(ctx context.Context, cardID, beforeID int64, limit int) ([]db.VirtualCardEntry, error)
}

// VirtualGateway is the Gateway over the virtual cards, plus what /admin/cards does with them.
type VirtualGateway struct {
	store CardStore
	clk   clock.Clock
	log   *slog.Logger
}

var _ Gateway = (*VirtualGateway)(nil)

// NewVirtualGateway builds the simulated gateway.
func NewVirtualGateway(store CardStore, clk clock.Clock, log *slog.Logger) *VirtualGateway {
	return &VirtualGateway{store: store, clk: clk, log: log}
}

func cardOf(c db.VirtualCard) Card { return Card{ID: c.ID, Last4: c.Last4()} }

// Verify implements Gateway.
func (g *VirtualGateway) Verify(ctx context.Context, d Details) (Card, error) {
	number := strings.NewReplacer(" ", "", "-", "").Replace(d.Number)
	// Before anything else: another number may be a real one, so it goes nowhere.
	if !strings.HasPrefix(number, TestPrefix) {
		return Card{}, ErrNotTestCard
	}
	if len(number) != numberLength {
		return Card{}, ErrWrongCard
	}
	c, ok, err := g.store.VirtualCardByNumber(ctx, number)
	if err != nil {
		return Card{}, fmt.Errorf("verify card: %w", err)
	}
	if !ok {
		return Card{}, ErrWrongCard
	}
	holder := strings.Join(strings.Fields(d.Holder), " ")
	month, year, ok := parseExpiry(d.Expiry)
	// The CVV is compared in constant time and whatever else is wrong.
	cvvOK := secretEqual(strings.TrimSpace(d.CVV), c.CVV)
	if !cvvOK || !ok || month != c.ExpiryMonth || year != c.ExpiryYear || !strings.EqualFold(holder, c.Holder) {
		return Card{}, ErrWrongCard
	}
	return cardOf(c), nil
}

// parseExpiry reads MM/YY or MM/YYYY.
func parseExpiry(s string) (month, year int64, ok bool) {
	m, y, found := strings.Cut(strings.TrimSpace(s), "/")
	m, y = strings.TrimSpace(m), strings.TrimSpace(y)
	if !found || (len(y) != 2 && len(y) != 4) {
		return 0, 0, false
	}
	month, errM := strconv.ParseInt(m, 10, 64)
	year, errY := strconv.ParseInt(y, 10, 64)
	if len(y) == 2 {
		year += 2000
	}
	return month, year, errM == nil && errY == nil
}

func secretEqual(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// Charge implements Gateway.
func (g *VirtualGateway) Charge(ctx context.Context, tx *sql.Tx, c Charge) (Result, error) {
	if c.CardID <= 0 || c.Amount <= 0 || c.Key == "" || c.Order == "" {
		return Result{}, ErrInvalidCharge
	}
	key := chargePrefix + c.Key
	old, found, err := db.VirtualCardEntryByKeyTx(ctx, tx, key)
	if err != nil {
		return Result{}, err
	}
	if found {
		if old.CardID != c.CardID || old.OrderRef != c.Order || old.Requested != c.Amount {
			return Result{}, ErrKeyReused
		}
		return g.earlier(ctx, tx, old, old.Requested)
	}
	paid, found, err := db.SucceededVirtualCardEntryTx(ctx, tx, c.Order, KindCharge)
	if err != nil {
		return Result{}, err
	}
	if found {
		return g.earlier(ctx, tx, paid, paid.Requested)
	}
	card, ok, err := db.VirtualCardTx(ctx, tx, c.CardID)
	if err != nil {
		return Result{}, err
	}
	if !ok {
		return Result{}, ErrUnknownCard
	}
	now := g.clk.Now()
	res := Result{Status: StatusSucceeded, Card: cardOf(card), Amount: c.Amount}
	behaviour := Behaviour(card.Behaviour)
	switch {
	case behaviour == BehaviourExpired || expired(card, now):
		res.Failure = FailureCardExpired
	case behaviour == BehaviourDeclined, behaviour == BehaviourRenewalDeclined && c.Renewal:
		res.Failure = FailureCardDeclined
	case behaviour == BehaviourOTP && !c.Renewal && c.OTP == "":
		res.Status = StatusOTPRequired
		return res, nil
	case behaviour == BehaviourOTP && !c.Renewal && !secretEqual(strings.TrimSpace(c.OTP), card.OTP):
		res.Failure = FailureOTP
	default:
		if behaviour == BehaviourSlow && !c.Renewal {
			submitted := c.SubmittedAt
			if submitted.IsZero() {
				submitted = now
			}
			if ready := submitted.Add(SlowDelay); now.Before(ready) {
				res.Status, res.ReadyAt = StatusProcessing, ready
				return res, nil
			}
		}
		if card.Balance < c.Amount {
			res.Failure = FailureInsufficientFunds
		}
	}
	e := db.VirtualCardEntry{
		CardID: card.ID, UserID: c.UserID, Kind: KindCharge, Status: string(StatusSucceeded), Amount: -c.Amount, Requested: c.Amount,
		OrderRef: c.Order, IdempotencyKey: key, Product: c.Product, Renewal: c.Renewal, CreatedAt: now.UnixMilli(),
	}
	if res.Failure != "" {
		res.Status = StatusDeclined
		e.Status, e.Amount, e.FailureCode = string(StatusDeclined), 0, res.Failure
	}
	if _, err := db.AddVirtualCardEntryTx(ctx, tx, e); err != nil {
		return Result{}, err
	}
	return res, nil
}

// expired reports whether the month printed on the card is over.
func expired(c db.VirtualCard, now time.Time) bool {
	// Day 1 of the month after.
	return !now.Before(time.Date(int(c.ExpiryYear), time.Month(c.ExpiryMonth)+1, 1, 0, 0, 0, 0, time.UTC))
}

// earlier is the Result of a line written before.
func (g *VirtualGateway) earlier(ctx context.Context, tx *sql.Tx, e db.VirtualCardEntry, amount int64) (Result, error) {
	card, ok, err := db.VirtualCardTx(ctx, tx, e.CardID)
	if err != nil {
		return Result{}, err
	}
	if !ok {
		return Result{}, ErrUnknownCard
	}
	return Result{Status: Status(e.Status), Failure: e.FailureCode, Card: cardOf(card), Amount: amount, Duplicate: true}, nil
}

// Refund implements Gateway.
func (g *VirtualGateway) Refund(ctx context.Context, tx *sql.Tx, order string) (Result, error) {
	done, found, err := db.SucceededVirtualCardEntryTx(ctx, tx, order, KindRefund)
	if err != nil {
		return Result{}, err
	}
	if found {
		return g.earlier(ctx, tx, done, done.Amount)
	}
	paid, found, err := db.SucceededVirtualCardEntryTx(ctx, tx, order, KindCharge)
	if err != nil {
		return Result{}, err
	}
	if !found {
		return Result{}, ErrNothingToRefund
	}
	e, err := db.AddVirtualCardEntryTx(ctx, tx, db.VirtualCardEntry{
		CardID: paid.CardID, UserID: paid.UserID, Kind: KindRefund, Status: string(StatusSucceeded), Amount: -paid.Amount,
		OrderRef: order, IdempotencyKey: refundPrefix + order, Product: paid.Product, CreatedAt: g.clk.Now().UnixMilli(),
	})
	if err != nil {
		return Result{}, err
	}
	res, err := g.earlier(ctx, tx, e, e.Amount)
	res.Duplicate = false
	return res, err
}

// ---- the operator's side (/admin/cards) ----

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
