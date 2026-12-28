package payment

// Vòng đời một thanh toán: pending -> (OTP) -> processing -> succeeded, hoặc canceled / expired.
//
// Luật giữ tiền đúng:
//   - Verify (đọc thẻ) chạy ngoài transaction; thu tiền, đổi trạng thái, ghi giao dịch, cộng credit và ghi sự
//     kiện chạy trong MỘT transaction, đọc lại thanh toán ngay trong đó. DB chỉ có một kết nối ghi, nên bấm trả
//     tiền hai lần, hai tab, hay hết hạn đúng lúc trả: chỉ một bên thắng.
//   - Mỗi lần thử sai tăng `failures`. Form mang theo số đó; form cũ (bấm hai lần, tab khác) bị bỏ qua. Số đó
//     cũng đánh số mã lần thử gửi cổng ("payment:<id>:<lần>").

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Statuses of a payment (api.md §19.2).
const (
	PaymentPending    = "pending"
	PaymentProcessing = "processing"
	PaymentSucceeded  = "succeeded"
	PaymentCanceled   = "canceled"
	PaymentExpired    = "expired"
)

// Kinds of what is paid for, in payments, the history (api.md §19.4) and the
// events. A payment that buys a plan has KindSubscriptionPurchase; its history
// line says KindSubscriptionRenewal when it paid an owed period.
const (
	KindTopUpPurchase        = "topup"
	KindSubscriptionPurchase = "subscription_purchase"
	KindSubscriptionRenewal  = "subscription_renewal"
)

// Results of a line of the history (api.md §19.4).
const (
	TransactionSucceeded = "succeeded"
	TransactionFailed    = "failed"
)

// Why the page refused a form without charging anything.
const (
	noticeNotTestCard  = "not_test_card"
	noticeWrongCard    = "wrong_card"
	noticeCodeRequired = "code_required"
)

const (
	// PaymentTTL is how long a payment can be paid.
	PaymentTTL = 15 * time.Minute
	// MaxFailures wrong tries are allowed; one more cancels the payment.
	MaxFailures = 10
	// linkKept is how long after expiresAt the page still shows how it ended.
	linkKept = 24 * time.Hour

	orderPrefix = "payment:"
	// tokenLength of a page code: 32 bytes in base64url.
	tokenLength = 43
)

var (
	// ErrPaymentNotFound means there is no such payment, or it is not this user's.
	ErrPaymentNotFound = errors.New("payment: not found")
	// ErrUnknownProduct means nothing with this id is for sale.
	ErrUnknownProduct = errors.New("payment: unknown product")
	// errStale means a form or a job came too late: nothing is changed.
	errStale = errors.New("payment: nothing to do")
)

// Repository is the persistence the service needs (implemented by *db.DB).
type Repository interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	Payment(ctx context.Context, id string) (db.Payment, bool, error)
	PaymentByTokenHash(ctx context.Context, hash string) (db.Payment, bool, error)
	DuePayments(ctx context.Context, nowMillis int64) ([]string, error)
	ExpirePayments(ctx context.Context, nowMillis int64) (int64, error)
	PaymentTransactions(ctx context.Context, userID, productType string, before int64, limit int) ([]db.PaymentTransaction, error)
	AdminPaymentTransactions(ctx context.Context, userID, status string, before int64, limit int) ([]db.AdminTransaction, error)
	PaymentTransaction(ctx context.Context, id string) (db.AdminTransaction, bool, error)
	OrderTransactions(ctx context.Context, order string) ([]db.PaymentTransaction, error)
	Subscription(ctx context.Context, userID string) (db.Subscription, bool, error)
	DueSubscriptions(ctx context.Context, nowMillis int64, limit int) ([]string, error)
	PostponeSubscription(ctx context.Context, userID string, atMillis int64) error
	SubscriptionPeriods(ctx context.Context, userID string, limit int) ([]db.SubscriptionPeriod, error)
	AdminSubscriptions(ctx context.Context, f db.SubscriptionFilter, limit, offset int) ([]db.AdminSubscription, int64, error)
	TestAccount(ctx context.Context, userID string) (bool, error)
	TestAccounts(ctx context.Context, limit int) ([]db.TestAccount, error)
}

// Credits adds what was bought (implemented by *credit.Service).
type Credits interface {
	Apply(ctx context.Context, tx *sql.Tx, c credit.Change) (credit.Result, error)
	Account(ctx context.Context, userID string) (db.CreditAccount, bool, error)
}

// Recorder writes server events (implemented by *events.Service).
type Recorder interface {
	Record(ctx context.Context, tx *sql.Tx, e events.Event) error
}

// Config is what the service takes from the environment.
type Config struct {
	BaseURL string // public origin of this server, the start of checkoutUrl
	// LinkSecret makes the code of a page link from the payment id, so that a
	// request sent again gets the same link while only a hash is stored.
	LinkSecret []byte
}

// Service runs the payments.
type Service struct {
	store   Repository
	gateway Gateway
	credits Credits
	events  Recorder
	cfg     Config
	linkKey []byte
	clk     clock.Clock
	log     *slog.Logger
}

// NewService builds the service.
func NewService(store Repository, gateway Gateway, credits Credits, recorder Recorder, cfg Config, clk clock.Clock, log *slog.Logger) *Service {
	mac := hmac.New(sha256.New, cfg.LinkSecret)
	mac.Write([]byte("pokepoke/pay-link/v1"))
	return &Service{store: store, gateway: gateway, credits: credits, events: recorder, cfg: cfg, linkKey: mac.Sum(nil), clk: clk, log: log}
}

func (s *Service) token(paymentID string) string {
	mac := hmac.New(sha256.New, s.linkKey)
	mac.Write([]byte(paymentID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// View is a payment as the app sees it (api.md §19.2).
type View struct {
	ID              string  `json:"id"`
	ProductID       string  `json:"productId"`
	AmountVND       int64   `json:"amountVnd"`
	Status          string  `json:"status"`
	LastFailureCode *string `json:"lastFailureCode"`
	CreditBalance   *int64  `json:"creditBalance"`
	CreatedAt       string  `json:"createdAt"`
	ExpiresAt       string  `json:"expiresAt"`
}

func isoTime(ms int64) string { return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05Z") }

// status is the status of p now: the job writes "expired" a little later.
func (s *Service) status(p db.Payment) string {
	if p.Status == PaymentPending && s.clk.Now().UnixMilli() >= p.ExpiresAt {
		return PaymentExpired
	}
	return p.Status
}

func (s *Service) view(ctx context.Context, p db.Payment) (View, error) {
	v := View{
		ID: p.ID, ProductID: p.ProductID, AmountVND: p.AmountVND, Status: s.status(p),
		CreatedAt: isoTime(p.CreatedAt), ExpiresAt: isoTime(p.ExpiresAt),
	}
	if p.FailureCode != "" {
		v.LastFailureCode = &p.FailureCode
	}
	if p.Status == PaymentSucceeded && p.Kind == KindTopUpPurchase {
		a, ok, err := s.credits.Account(ctx, p.UserID)
		if err != nil {
			return View{}, fmt.Errorf("read credit: %w", err)
		}
		if ok {
			v.CreditBalance = &a.Balance // the balance now, not the one at payment time
		}
	}
	return v, nil
}

// Created is the answer of POST /v1/payments/orders.
type Created struct {
	Payment     View   `json:"payment"`
	CheckoutURL string `json:"checkoutUrl"`
}

// Create opens a payment of productID, or returns one there already is (isNew
// false): the one of requestID, or the open one reuse picks. A user has at most
// one open payment. ErrUnknownProduct, ErrSubscriptionExists,
// credit.ErrUnknownUser.
func (s *Service) Create(ctx context.Context, userID, requestID, productID string) (out Created, isNew bool, err error) {
	kind, price, credits, ok := product(productID)
	if !ok {
		return Created{}, false, ErrUnknownProduct
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Created{}, false, fmt.Errorf("generate payment id: %w", err)
	}
	client := httpx.ClientFrom(ctx)
	var p db.Payment
	err = s.store.InTx(ctx, func(tx *sql.Tx) error {
		exists, err := db.UserExistsTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		if !exists {
			return credit.ErrUnknownUser
		}
		old, found, err := db.PaymentByRequestTx(ctx, tx, userID, requestID)
		if err != nil {
			return err
		}
		if found {
			p = old
			// The signing key changed since: give the payment a link that works.
			if h := tokenHash(s.token(p.ID)); h != p.TokenHash {
				p.TokenHash = h
				return db.UpdatePaymentTx(ctx, tx, p)
			}
			return nil
		}
		now := s.clk.Now()
		open, err := db.OpenPaymentsTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		for _, o := range open {
			if o.Status == PaymentProcessing { // money may be on its way: no second payment
				p = o
				return nil
			}
		}
		if kind == KindSubscriptionPurchase {
			sub, found, err := db.SubscriptionTx(ctx, tx, userID)
			if err != nil {
				return err
			}
			if decidePurchase(sub, found, productID, now) == purchaseRefuse {
				return ErrSubscriptionExists
			}
		}
		reused, err := s.reuse(ctx, tx, open, db.Payment{
			RequestID: requestID, ProductID: productID, AmountVND: price, Credits: credits,
		}, now)
		if err != nil {
			return err
		}
		if reused != nil {
			p = *reused
			return nil
		}
		p = db.Payment{
			ID: id.String(), UserID: userID, RequestID: requestID, Kind: kind, ProductID: productID,
			AmountVND: price, Credits: credits, Status: PaymentPending, TokenHash: tokenHash(s.token(id.String())),
			InstallationID: client.InstallationID, SessionID: client.SessionID,
			CreatedAt: now.UnixMilli(), ExpiresAt: now.Add(PaymentTTL).UnixMilli(), UpdatedAt: now.UnixMilli(),
		}
		isNew = true
		if err := db.InsertPaymentTx(ctx, tx, p); err != nil {
			return err
		}
		return s.events.Record(ctx, tx, events.Event{
			Name: events.PaymentCreated, UserID: userID, InstallationID: client.InstallationID, SessionID: client.SessionID,
			Properties: map[string]any{"kind": kind, "productId": productID},
		})
	})
	if err != nil {
		return Created{}, false, fmt.Errorf("create payment: %w", err)
	}
	v, err := s.view(ctx, p)
	if err != nil {
		return Created{}, false, err
	}
	return Created{Payment: v, CheckoutURL: s.cfg.BaseURL + pagePrefix + s.token(p.ID)}, isNew, nil
}

// reuse gives the open payment of the same purchase as want a new start: full
// time, the first step, the request id of want. nil = there is none. The other
// pending ones are canceled, so an old page can not pay any more.
func (s *Service) reuse(ctx context.Context, tx *sql.Tx, open []db.Payment, want db.Payment, now time.Time) (*db.Payment, error) {
	var reused *db.Payment
	for _, o := range open {
		if s.status(o) != PaymentPending {
			continue // the job marks it expired
		}
		o.CardID, o.Notice, o.UpdatedAt = 0, "", now.UnixMilli()
		if reused == nil && o.ProductID == want.ProductID && o.AmountVND == want.AmountVND && o.Credits == want.Credits {
			o.RequestID, o.FailureCode, o.TokenHash = want.RequestID, "", tokenHash(s.token(o.ID))
			o.ExpiresAt = now.Add(PaymentTTL).UnixMilli()
			reused = &o
		} else {
			o.Status = PaymentCanceled
		}
		if err := db.UpdatePaymentTx(ctx, tx, o); err != nil {
			return nil, err
		}
	}
	return reused, nil
}

// Get returns a payment of userID.
func (s *Service) Get(ctx context.Context, userID, id string) (View, error) {
	p, ok, err := s.store.Payment(ctx, id)
	if err != nil {
		return View{}, err
	}
	if !ok || p.UserID != userID {
		return View{}, ErrPaymentNotFound
	}
	return s.view(ctx, p)
}

// byToken finds the payment of a page code. Its Status is the one now.
func (s *Service) byToken(ctx context.Context, token string) (db.Payment, error) {
	if len(token) != tokenLength {
		return db.Payment{}, ErrPaymentNotFound
	}
	p, ok, err := s.store.PaymentByTokenHash(ctx, tokenHash(token))
	if err != nil {
		return db.Payment{}, err
	}
	if !ok || s.clk.Now().UnixMilli() >= p.ExpiresAt+linkKept.Milliseconds() {
		return db.Payment{}, ErrPaymentNotFound
	}
	p.Status = s.status(p)
	return p, nil
}

// change reads payment id inside a write transaction, lets fn change it and
// stores it. errStale from fn leaves everything as it is and is not an error.
func (s *Service) change(ctx context.Context, id string, fn func(tx *sql.Tx, p *db.Payment) error) error {
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		p, ok, err := db.PaymentTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if !ok { // deleted with its account
			return errStale
		}
		if err := fn(tx, &p); err != nil {
			return err
		}
		p.UpdatedAt = s.clk.Now().UnixMilli()
		return db.UpdatePaymentTx(ctx, tx, p)
	})
	if errors.Is(err, errStale) {
		return nil
	}
	return err
}

// open reports whether p can still be paid by the form made after `seen` wrong
// tries (-1 = whatever the form).
func (s *Service) open(p db.Payment, seen int64) error {
	if s.status(p) != PaymentPending || (seen >= 0 && p.Failures != seen) {
		return errStale
	}
	return nil
}

// failTry counts a wrong try; one too many cancels the payment.
func failTry(p *db.Payment) {
	p.Failures++
	p.Status = PaymentPending
	if p.Failures > MaxFailures {
		p.Status, p.CardID = PaymentCanceled, 0
	}
}

// PayWithCard is the card form of the page. p is what byToken returned, seen
// the failure count the form was made with. The card details go no further than
// Gateway.Verify.
func (s *Service) PayWithCard(ctx context.Context, p db.Payment, seen int64, d Details) error {
	if s.open(p, seen) != nil {
		return nil
	}
	card, err := s.gateway.Verify(ctx, d)
	notice := ""
	switch {
	case errors.Is(err, ErrNotTestCard):
		notice = noticeNotTestCard
	case errors.Is(err, ErrWrongCard):
		notice = noticeWrongCard
	case err != nil:
		return fmt.Errorf("pay: %w", err)
	}
	return s.change(ctx, p.ID, func(tx *sql.Tx, p *db.Payment) error {
		if err := s.open(*p, seen); err != nil {
			return err
		}
		if notice != "" {
			p.Notice, p.CardID = notice, 0
			failTry(p)
			return nil
		}
		return s.charge(ctx, tx, p, card.ID, "")
	})
}

// PayWithCode is the one-time code form of the page.
func (s *Service) PayWithCode(ctx context.Context, p db.Payment, seen int64, code string) error {
	code = strings.TrimSpace(code)
	return s.change(ctx, p.ID, func(tx *sql.Tx, p *db.Payment) error {
		if err := s.open(*p, seen); err != nil {
			return err
		}
		if p.CardID == 0 {
			return errStale
		}
		if code == "" {
			p.Notice = noticeCodeRequired
			return nil
		}
		return s.charge(ctx, tx, p, p.CardID, code)
	})
}

// Cancel is the cancel button of the page.
func (s *Service) Cancel(ctx context.Context, p db.Payment) error {
	return s.change(ctx, p.ID, func(_ *sql.Tx, p *db.Payment) error {
		if err := s.open(*p, -1); err != nil {
			return err
		}
		p.Status, p.CardID, p.Notice = PaymentCanceled, 0, ""
		return nil
	})
}

// ChangeCard leaves the code step to type another card.
func (s *Service) ChangeCard(ctx context.Context, p db.Payment) error {
	return s.change(ctx, p.ID, func(_ *sql.Tx, p *db.Payment) error {
		if err := s.open(*p, -1); err != nil {
			return err
		}
		p.CardID, p.Notice = 0, ""
		return nil
	})
}

// charge asks the gateway for the money of p and applies the answer, all in tx.
// What a plan payment buys is decided here, so it can not buy a plan twice.
func (s *Service) charge(ctx context.Context, tx *sql.Tx, p *db.Payment, cardID int64, code string) error {
	at := s.clk.Now()
	now := at.UnixMilli()
	order := orderPrefix + p.ID
	var plan *sale // nil = a top up
	if p.Kind != KindTopUpPurchase {
		v, ok, err := s.planSale(ctx, tx, *p, at)
		if err != nil {
			return err
		}
		if !ok { // the account got the plan since this payment was made
			p.Status, p.CardID, p.Notice = PaymentCanceled, 0, noticeSubscribed
			return nil
		}
		plan, order = &v, v.next.OrderRef
	}
	c := Charge{
		CardID: cardID, Amount: p.AmountVND, Order: order, UserID: p.UserID, Product: p.ProductID, OTP: code,
		Key: orderPrefix + p.ID + ":" + strconv.FormatInt(p.Failures+1, 10), SubmittedAt: at,
	}
	if p.Status == PaymentProcessing { // the same request again
		c.Key, c.SubmittedAt = p.ChargeKey, time.UnixMilli(p.SubmittedAt)
	}
	res, err := s.gateway.Charge(ctx, tx, c)
	if err != nil {
		return fmt.Errorf("charge: %w", err)
	}
	if plan != nil && res.Duplicate { // an order paid before buys no second period
		return fmt.Errorf("charge: order %s was paid before", order)
	}
	p.Notice, p.CardID, p.CardLast4 = "", res.Card.ID, res.Card.Last4
	switch res.Status {
	case StatusOTPRequired:
		return nil
	case StatusProcessing:
		p.Status, p.ChargeKey, p.SubmittedAt, p.ReadyAt = PaymentProcessing, c.Key, c.SubmittedAt.UnixMilli(), res.ReadyAt.UnixMilli()
		return nil
	case StatusSucceeded:
		p.Status, p.FailureCode = PaymentSucceeded, ""
		return s.settle(ctx, tx, p, plan, res, now)
	case StatusDeclined:
		if err := s.settle(ctx, tx, p, plan, res, now); err != nil {
			return err
		}
		p.FailureCode = res.Failure
		if res.Failure != FailureOTP { // only a wrong code keeps the card
			p.CardID = 0
		}
		failTry(p)
		return nil
	default:
		return fmt.Errorf("charge: unknown status %q", res.Status)
	}
}

// settle writes what a finished charge of a payment leaves behind: the history
// line, what a successful one bought and the event.
func (s *Service) settle(ctx context.Context, tx *sql.Tx, p *db.Payment, plan *sale, res Result, now int64) error {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("generate transaction id: %w", err)
	}
	line := db.PaymentTransaction{
		ID: id.String(), UserID: p.UserID, Kind: p.Kind, ProductID: p.ProductID, AmountVND: p.AmountVND,
		Status: TransactionSucceeded, CardID: res.Card.ID, CardLast4: res.Card.Last4, Credits: p.Credits,
		OrderRef: orderPrefix + p.ID, CreatedAt: now,
	}
	if plan != nil {
		line.Kind, line.OrderRef = plan.kind, plan.next.OrderRef
		line.PeriodStart, line.PeriodEnd = plan.next.PeriodStart, plan.next.PeriodEnd
	}
	from := events.Event{UserID: p.UserID, InstallationID: p.InstallationID, SessionID: p.SessionID}
	if err := s.writeLine(ctx, tx, line, res, from); err != nil {
		return err
	}
	switch {
	case res.Status != StatusSucceeded:
		return nil
	case plan != nil:
		return s.periodPaid(ctx, tx, *plan, res.Card, p.InstallationID, p.SessionID, time.UnixMilli(now))
	}
	if _, err := s.credits.Apply(ctx, tx, credit.Change{
		UserID: p.UserID, Amount: p.Credits, Reason: credit.ReasonTopup, Key: orderPrefix + p.ID,
	}); err != nil {
		return fmt.Errorf("add credit: %w", err)
	}
	return nil
}

// writeLine stores a history line, marked failed when res is a decline, and
// records its payment event for the client of from.
func (s *Service) writeLine(ctx context.Context, tx *sql.Tx, line db.PaymentTransaction, res Result, from events.Event) error {
	from.Name = events.PaymentSucceeded
	from.Properties = map[string]any{"kind": line.Kind, "productId": line.ProductID}
	if res.Status == StatusDeclined {
		line.Status, line.FailureCode = TransactionFailed, res.Failure
		from.Name = events.PaymentFailed
		from.Properties["failureCode"] = res.Failure
	}
	if err := db.InsertPaymentTransactionTx(ctx, tx, line); err != nil {
		return err
	}
	return s.events.Record(ctx, tx, from)
}

// RunOnce expires unpaid payments and finishes the slow charges that are due.
// Everything it needs is in the database, so it goes on after a restart.
func (s *Service) RunOnce(ctx context.Context) (expired int64, finished int, err error) {
	now := s.clk.Now().UnixMilli()
	expired, err = s.store.ExpirePayments(ctx, now)
	if err != nil {
		return 0, 0, err
	}
	due, err := s.store.DuePayments(ctx, now)
	if err != nil {
		return expired, 0, err
	}
	var errs []error
	for _, id := range due {
		if ctx.Err() != nil {
			return expired, finished, ctx.Err()
		}
		done := false
		err := s.change(ctx, id, func(tx *sql.Tx, p *db.Payment) error {
			if p.Status != PaymentProcessing {
				return errStale
			}
			if err := s.charge(ctx, tx, p, p.CardID, ""); err != nil {
				return err
			}
			done = p.Status != PaymentProcessing
			return nil
		})
		switch {
		case err != nil: // one broken payment does not stop the others
			errs = append(errs, fmt.Errorf("finish payment %s: %w", id, err))
		case done:
			finished++
		}
	}
	return expired, finished, errors.Join(errs...)
}
