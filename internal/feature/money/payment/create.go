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

// createRequest is what the app asks to buy.
type createRequest struct {
	userID, requestID, productID string
	kind                         string
	price, credits               int64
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
	req := createRequest{userID: userID, requestID: requestID, productID: productID, kind: kind, price: price, credits: credits}
	var p db.Payment
	err = s.store.InTx(ctx, func(tx *sql.Tx) error {
		p, isNew, err = s.createTx(ctx, tx, req)
		return err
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

// createTx picks the payment of req, in this order: the one this request already
// made, one whose money may be on its way, an open one, a new one.
func (s *Service) createTx(ctx context.Context, tx *sql.Tx, req createRequest) (p db.Payment, isNew bool, err error) {
	exists, err := db.UserExistsTx(ctx, tx, req.userID)
	if err != nil {
		return p, false, err
	}
	if !exists {
		return p, false, credit.ErrUnknownUser
	}
	p, found, err := s.sameRequest(ctx, tx, req)
	if err != nil || found {
		return p, false, err
	}
	now := s.clk.Now()
	open, err := db.OpenPaymentsTx(ctx, tx, req.userID)
	if err != nil {
		return p, false, err
	}
	for _, o := range open {
		if o.Status == PaymentProcessing { // money may be on its way: no second payment
			return o, false, nil
		}
	}
	if err := checkPurchase(ctx, tx, req, now); err != nil {
		return p, false, err
	}
	reused, err := s.reuse(ctx, tx, open, db.Payment{
		RequestID: req.requestID, ProductID: req.productID, AmountVND: req.price, Credits: req.credits,
	}, now)
	if err != nil {
		return p, false, err
	}
	if reused != nil {
		return *reused, false, nil
	}
	p, err = s.insertPayment(ctx, tx, req, now)
	return p, true, err
}

// sameRequest finds the payment an earlier call with the request id of req made.
func (s *Service) sameRequest(ctx context.Context, tx *sql.Tx, req createRequest) (db.Payment, bool, error) {
	p, found, err := db.PaymentByRequestTx(ctx, tx, req.userID, req.requestID)
	if err != nil || !found {
		return db.Payment{}, false, err
	}
	// The signing key changed since: give the payment a link that works.
	if h := tokenHash(s.token(p.ID)); h != p.TokenHash {
		p.TokenHash = h
		if err := db.UpdatePaymentTx(ctx, tx, p); err != nil {
			return db.Payment{}, false, err
		}
	}
	return p, true, nil
}

// checkPurchase refuses a plan the user already has.
func checkPurchase(ctx context.Context, tx *sql.Tx, req createRequest, now time.Time) error {
	if req.kind != KindSubscriptionPurchase {
		return nil
	}
	sub, found, err := db.SubscriptionTx(ctx, tx, req.userID)
	if err != nil {
		return err
	}
	if decidePurchase(sub, found, req.productID, now) == purchaseRefuse {
		return ErrSubscriptionExists
	}
	return nil
}

// insertPayment stores a new payment of req and its event.
func (s *Service) insertPayment(ctx context.Context, tx *sql.Tx, req createRequest, now time.Time) (db.Payment, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return db.Payment{}, fmt.Errorf("generate payment id: %w", err)
	}
	client := httpx.ClientFrom(ctx)
	p := db.Payment{
		ID: id.String(), UserID: req.userID, RequestID: req.requestID, Kind: req.kind, ProductID: req.productID,
		AmountVND: req.price, Credits: req.credits, Status: PaymentPending, TokenHash: tokenHash(s.token(id.String())),
		InstallationID: client.InstallationID, SessionID: client.SessionID,
		CreatedAt: now.UnixMilli(), ExpiresAt: now.Add(PaymentTTL).UnixMilli(), UpdatedAt: now.UnixMilli(),
	}
	if err := db.InsertPaymentTx(ctx, tx, p); err != nil {
		return db.Payment{}, err
	}
	return p, s.events.Record(ctx, tx, events.Event{
		Name: events.PaymentCreated, UserID: req.userID, InstallationID: client.InstallationID, SessionID: client.SessionID,
		Properties: map[string]any{"kind": req.kind, "productId": req.productID},
	})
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
