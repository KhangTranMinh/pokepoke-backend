package payment

// Một thanh toán như app thấy.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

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
		CreatedAt: text.ISOMillis(p.CreatedAt), ExpiresAt: text.ISOMillis(p.ExpiresAt),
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

func (s *Service) token(paymentID string) string {
	mac := hmac.New(sha256.New, s.linkKey)
	mac.Write([]byte(paymentID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
