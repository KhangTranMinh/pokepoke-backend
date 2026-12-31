package payment

// Vòng đời một thanh toán: pending -> (OTP) -> processing -> succeeded, hoặc canceled / expired.
//
// Luật giữ tiền đúng:
//   - Verify (đọc thẻ) chạy ngoài transaction; thu tiền, đổi trạng thái, ghi giao dịch, cộng credit và ghi sự
//     kiện chạy trong MỘT transaction, đọc lại thanh toán ngay trong đó. DB chỉ có một kết nối ghi, nên bấm trả
//     tiền hai lần, hai tab, hay hết hạn đúng lúc trả: chỉ một bên thắng.
//   - Mỗi lần thử sai tăng `failures`. Form mang theo số đó; form cũ (bấm hai lần, tab khác) bị bỏ qua. Số đó
//     cũng đánh số mã lần thử gửi cổng ("payment:<id>:<lần>").
//
// Đọc theo thứ tự: create.go (app tạo) → web.go + pay.go (trang trả tiền) → charge.go (thu tiền, ghi sổ) →
// job.go (thẻ chậm, hết hạn). File này giữ phần chung: trạng thái, Service, cách app thấy một thanh toán.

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
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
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
