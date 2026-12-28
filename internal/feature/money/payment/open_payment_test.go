package payment_test

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
)

const reqC = "5b7f3c0e-0d0a-4d0e-8a53-7a1d2c33b7c3"

// again presses "buy" when a payment may be open: 200, its id, page and body.
func (e *env) again(user, request, product string) (id, page string, body map[string]any) {
	e.t.Helper()
	w, out := e.api(user, "POST", "/v1/payments/orders", `{"requestId":"`+request+`","productId":"`+product+`"}`)
	if w.Code != http.StatusOK {
		e.t.Fatal(w.Code, w.Body.String())
	}
	body = out["payment"].(map[string]any)
	return body["id"].(string), strings.TrimPrefix(out["checkoutUrl"].(string), baseURL), body
}

func TestCreate_SamePurchaseReusesTheOpenPaymentWithFullTime(t *testing.T) {
	e := newEnv(t, "u1")
	id, page := e.buy("u1", reqA, "credit_300")
	e.payWith(page, cardDeclined)
	has(t, e.payWith(page, cardOTP), "One-time code")
	e.clk.add(14 * time.Minute)
	id2, page2, p := e.again("u1", reqB, "credit_300")
	if id2 != id || page2 != page || p["expiresAt"] != "2027-01-20T08:29:00Z" || p["lastFailureCode"] != nil || p["status"] != "pending" {
		t.Fatal(id2, page2, p)
	}
	// It starts at the first step, without the message of the last visit.
	if _, body := e.get(page, "en"); !strings.Contains(body, `name="number"`) || strings.Contains(body, "declined.") {
		t.Fatal(body)
	}
	// The answer got lost: the request sent again finds the same payment.
	if id3, _, _ := e.again("u1", reqB, "credit_300"); id3 != id {
		t.Fatal(id3)
	}
	e.clk.add(10 * time.Minute) // after the first deadline
	has(t, e.payWith(page, cardOK), "Payment successful")
	e.paidOnce("u1", id)
	if n := e.count("SELECT COUNT(*) FROM events WHERE name = 'payment_created'"); n != 1 {
		t.Fatal("created events", n)
	}
	// Paid: the next press is a new payment.
	if next, _ := e.buy("u1", reqC, "credit_300"); next == id {
		t.Fatal(next)
	}
}

func TestCreate_AnotherProductCancelsTheOpenPayment(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	old, oldPage := e.buy("u1", reqA, "credit_300")
	others, _ := e.buy("u2", reqA, "credit_300")
	form := cardOK.fill(e.form(oldPage))
	id, page := e.buy("u1", reqB, "credit_100")
	if id == old || e.status("u1", old)["status"] != "canceled" || e.status("u2", others)["status"] != "pending" {
		t.Fatal(e.status("u1", old), e.status("u2", others))
	}
	// The page left open in the browser takes no money.
	e.post(oldPage, form)
	if _, body := e.get(oldPage, "en"); !strings.Contains(body, "Payment canceled") || e.balance("u1") != 20 {
		t.Fatal(body)
	}
	has(t, e.payWith(page, cardOK), "Payment successful")
	if b := e.balance("u1"); b != 120 {
		t.Fatal(b)
	}
}

func TestCreate_WhileASlowCardIsProcessedOpensNothingNew(t *testing.T) {
	e := newEnv(t, "u1")
	id, page := e.buy("u1", reqA, "credit_300")
	e.payWith(page, cardSlow)
	for request, product := range map[string]string{reqB: "credit_300", reqC: "credit_100"} {
		got, gotPage, p := e.again("u1", request, product)
		if got != id || gotPage != page || p["status"] != "processing" || p["productId"] != "credit_300" {
			t.Fatal(got, p)
		}
	}
	e.clk.add(payment.SlowDelay)
	e.job()
	e.paidOnce("u1", id)
}

func TestCreate_AnExpiredOrCanceledPaymentIsNotReused(t *testing.T) {
	e := newEnv(t, "u1")
	first, page := e.buy("u1", reqA, "credit_300")
	e.clk.add(payment.PaymentTTL) // the job has not run yet
	second, page2 := e.buy("u1", reqB, "credit_300")
	e.send(page2, url.Values{"action": {"cancel"}})
	third, _ := e.buy("u1", reqC, "credit_300")
	if first == second || second == third || page == page2 {
		t.Fatal(first, second, third)
	}
	if s := e.status("u1", first)["status"]; s != "expired" {
		t.Fatal(s)
	}
}

func TestCreate_ManyPressesAtOnceLeaveOneOpenPayment(t *testing.T) {
	e := newEnv(t, "u1")
	products := []string{"credit_100", "credit_300", "credit_1000"}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			request := reqA[:len(reqA)-2] + string(rune('a'+i%6)) + string(rune('0'+i%10))
			e.api("u1", "POST", "/v1/payments/orders", `{"requestId":"`+request+`","productId":"`+products[i%3]+`"}`)
		})
	}
	wg.Wait()
	if n := e.count("SELECT COUNT(*) FROM payments WHERE status = 'pending'"); n != 1 {
		t.Fatal("open payments", n)
	}
}
