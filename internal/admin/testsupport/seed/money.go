package seed

import (
	"context"
	"database/sql"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const (
	// SaleA is the id of a history line.
	SaleA = "00000000-0000-7000-8000-00000000000a"
	// SaleB is the second one.
	SaleB = "00000000-0000-7000-8000-00000000000b"
)

// Sale writes what a payment of 300 credit leaves behind (card, credit,
// history) for FlagUser and returns the id of the history line. status "failed"
// writes only the history line.
func Sale(t *testing.T, e *server.Env, id, status string) string {
	t.Helper()
	ctx := context.Background()
	credits := e.Cfg.Credits.(*credit.Service)
	line := db.PaymentTransaction{
		ID: id, UserID: FlagUser, Kind: payment.KindTopUpPurchase, ProductID: "credit_300", AmountVND: 25_000, Status: status,
		CardID: 1, CardLast4: "0103", Credits: 300, OrderRef: "payment:" + id, CreatedAt: e.Clk.Now().UnixMilli(),
	}
	if status == payment.TransactionSucceeded {
		pay25(t, e, line.OrderRef)
	} else {
		line.FailureCode = "card_declined"
	}
	err := e.DB.InTx(ctx, func(tx *sql.Tx) error {
		if status == payment.TransactionSucceeded {
			if _, err := credits.Apply(ctx, tx, credit.Change{UserID: FlagUser, Amount: 300, Reason: credit.ReasonTopup, Key: line.OrderRef}); err != nil {
				return err
			}
		}
		return db.InsertPaymentTransactionTx(ctx, tx, line)
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// pay25 charges card 1 25.000đ for order.
func pay25(t *testing.T, e *server.Env, order string) {
	t.Helper()
	gw := payment.NewVirtualGateway(e.DB, e.Clk, e.Cfg.Log)
	err := e.DB.InTx(context.Background(), func(tx *sql.Tx) error {
		_, err := gw.Charge(t.Context(), tx, payment.Charge{CardID: 1, Amount: 25_000, Order: order, Key: order, UserID: FlagUser, Product: "credit_300"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Plan pays a monthly plan for FlagUser with card 1 through the service.
func Plan(t *testing.T, e *server.Env) {
	t.Helper()
	svc := e.Cfg.Subscriptions.(*payment.Service)
	out, _, err := svc.Create(t.Context(), FlagUser, "5b7f3c0e-0d0a-4d0e-8a53-7a1d2c33b7a1", payment.PlanMonthly)
	if err != nil {
		t.Fatal(err)
	}
	p, ok, err := e.DB.Payment(t.Context(), out.Payment.ID)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := svc.PayWithCard(t.Context(), p, 0, payment.Details{
		Number: "9999000000000103", Holder: "TEST SUCCESS", Expiry: "12/40", CVV: "123",
	}); err != nil {
		t.Fatal(err)
	}
}

// Charge charges a card the price of a monthly plan.
func Charge(t *testing.T, e *server.Env, card int64, order string) {
	t.Helper()
	gw := payment.NewVirtualGateway(e.DB, e.Clk, e.Cfg.Log)
	err := e.DB.InTx(context.Background(), func(tx *sql.Tx) error {
		_, err := gw.Charge(t.Context(), tx, payment.Charge{CardID: card, Amount: 99_000, Order: order, Key: order, UserID: FlagUser, Product: "monthly"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
