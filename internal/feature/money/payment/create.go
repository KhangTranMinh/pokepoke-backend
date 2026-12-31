package payment

// App tạo một thanh toán: gói mua, link trang trả tiền, dùng lại thanh toán đang mở.

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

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
