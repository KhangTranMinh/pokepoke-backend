package payment

// Cổng giả lập: 8 thẻ ảo, mỗi thẻ một kiểu kết quả. Số dư thẻ luôn bằng tổng các dòng trong sổ thẻ.
// Chống trùng: mã của lần thử (idempotency key) và mã đơn (order), cả hai có ràng buộc duy nhất trong DB.

import (
	"context"
	"crypto/subtle"
	"database/sql"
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

// CardStore is the persistence the gateway needs (implemented by *db.DB).
type CardStore interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	VirtualCards(ctx context.Context) ([]db.VirtualCard, error)
	VirtualCard(ctx context.Context, id int64) (db.VirtualCard, bool, error)
	VirtualCardByNumber(ctx context.Context, number string) (db.VirtualCard, bool, error)
	VirtualCardEntries(ctx context.Context, cardID, beforeID int64, limit int) ([]db.VirtualCardEntry, error)
}

// VirtualGateway is the Gateway over the virtual cards, plus what /admin/money/cards does with them.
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
