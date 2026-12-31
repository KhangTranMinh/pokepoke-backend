// Package payment is the SIMULATED payment of the app (docs/design.md §13.6,
// docs/api.md §19). No real card, bank or payment provider is involved: the
// only cards are the 8 virtual ones of migration 014, whose numbers, CVVs and
// code are public test data by design (this repository is public).
package payment

// Cổng thanh toán đứng sau interface Gateway. Bản giả lập (virtual_gateway.go) trừ tiền thẻ ảo trong DB, nên "thu tiền" và
// "cộng credit / bật gói" gộp được vào cùng một transaction của người gọi.

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"
)

// Gateway takes money from a card and gives it back.
//
// What runs where:
//   - Verify only reads, through the read pool. Call it outside a transaction.
//   - Charge and Refund run entirely inside the caller's write transaction tx
//     (db.InTx): they read and write through tx only, never open one of their
//     own and never call the network. So the money and what it pays for
//     (credit, subscription, payment row) commit or roll back together. Inside
//     the same tx the caller must not use WriteQ or InTx either (SQLite has one
//     write connection). A gateway of a real provider could not keep this
//     promise: it has to be called outside the transaction.
//
// A declined charge is a Result, not an error: its history line is kept only if
// the caller commits, so return nil from the InTx function. An error means
// nothing may be committed.
type Gateway interface {
	// Verify checks what a customer typed. It returns ErrNotTestCard for a
	// number not starting with 9999 and ErrWrongCard when anything else does
	// not match a card.
	Verify(ctx context.Context, d Details) (Card, error)
	// Charge takes c.Amount from a card Verify returned.
	Charge(ctx context.Context, tx *sql.Tx, c Charge) (Result, error)
	// Refund gives the whole amount of a paid order back to the card that paid,
	// once. ErrNothingToRefund when the order was never paid.
	Refund(ctx context.Context, tx *sql.Tx, order string) (Result, error)
}

var (
	// ErrNotTestCard refuses a number not starting with 9999, before anything
	// is looked up or stored with it.
	ErrNotTestCard = errors.New("payment: not a test card")
	// ErrWrongCard means number, holder, expiry and CVV do not all match.
	ErrWrongCard = errors.New("payment: wrong card details")
	// ErrUnknownCard means there is no card with this id.
	ErrUnknownCard = errors.New("payment: unknown card")
	// ErrKeyReused means a key was used before for another charge: a bug of the caller.
	ErrKeyReused = errors.New("payment: idempotency key used for another charge")
	// ErrInvalidCharge means the Charge is incomplete: a bug of the caller.
	ErrInvalidCharge = errors.New("payment: charge needs a card, a positive amount, a key and an order")
	// ErrNothingToRefund means the order has no successful charge.
	ErrNothingToRefund = errors.New("payment: order was not paid")
)

// Status is how a charge or refund ended.
type Status string

const (
	// StatusSucceeded means the money moved.
	StatusSucceeded Status = "succeeded"
	// StatusDeclined means nothing moved, Result.Failure says why. It is in the history.
	StatusDeclined Status = "declined"
	// StatusOTPRequired asks for the customer's code: charge again with it.
	// Nothing was written and the key is still unused.
	StatusOTPRequired Status = "otp_required"
	// StatusProcessing means: charge again, with the same request, from
	// Result.ReadyAt on. Nothing was written and the key is still unused.
	StatusProcessing Status = "processing"
)

// Failure codes of a declined charge (api.md §19.2).
const (
	FailureCardDeclined      = "card_declined"
	FailureInsufficientFunds = "insufficient_funds"
	FailureCardExpired       = "card_expired"
	FailureOTP               = "otp_failed"
)

// Details is what a customer types on the payment page.
type Details struct {
	Number string // spaces and dashes are ignored
	Holder string // case and extra spaces are ignored
	Expiry string // MM/YY or MM/YYYY
	CVV    string
}

const redacted = "card details (redacted)"

// String hides the card from fmt.
func (Details) String() string { return redacted }

// GoString hides the card from fmt's %#v.
func (Details) GoString() string { return redacted }

// LogValue hides the card from slog.
func (Details) LogValue() slog.Value { return slog.StringValue(redacted) }

// Card is what may be kept about a verified card: no number, CVV or code.
type Card struct {
	ID    int64
	Last4 string
}

// Charge asks for money.
type Charge struct {
	CardID int64 // Card.ID of Verify
	Amount int64 // VND, above 0
	// Order names what is paid for, e.g. "payment:<id>". An order is taken at
	// most once: charging a paid order again, with any key or card, returns the
	// first charge with Duplicate set (check Result.Card).
	Order string
	// Key names this attempt. The same key again returns what happened the first
	// time, also a decline; trying again after a decline needs a new key, e.g.
	// "payment:<id>:<attempt>".
	Key     string
	UserID  string // "" = none
	Product string // product id, shown in the card's history
	// Renewal marks a charge made without the customer: never a code, never
	// slow, and the card that refuses renewals declines it.
	Renewal bool
	OTP     string // what the customer typed, "" = not asked yet
	// SubmittedAt is when the customer pressed pay; a slow card answers
	// StatusProcessing until SlowDelay after it (zero = now). Keep it to
	// charge again later.
	SubmittedAt time.Time
}

// String hides the code from fmt.
func (c Charge) String() string { return "charge " + c.Order }

// GoString hides the code from fmt's %#v.
func (c Charge) GoString() string { return c.String() }

// LogValue hides the code from slog.
func (c Charge) LogValue() slog.Value { return slog.StringValue(c.String()) }

// Result is what happened.
type Result struct {
	Status    Status
	Failure   string    // of StatusDeclined
	Card      Card      // the card charged or refunded
	Amount    int64     // VND asked for, or given back
	ReadyAt   time.Time // of StatusProcessing
	Duplicate bool      // nothing was done now: this is the earlier charge or refund
}
