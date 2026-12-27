package payment_test

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// topUp buys 300 credit for user with cardOK and returns the id of the
// history line.
func (e *env) topUp(user, request string) string {
	e.t.Helper()
	id, page := e.buy(user, request, "credit_300")
	e.payWith(page, cardOK)
	return e.text("SELECT id FROM payment_transactions WHERE status = 'succeeded' AND order_ref = 'payment:' || ?", id)
}

func (e *env) text(query string, args ...any) string {
	e.t.Helper()
	var s string
	if err := e.db.Read.QueryRowContext(e.t.Context(), query, args...).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

// line is every column of one history line, to tell whether it changed.
func (e *env) line(id string) string {
	return e.text(`SELECT json_array(seq, id, user_id, kind, product_id, amount_vnd, status, failure_code, card_id, card_last4,
		credits, period_start, period_end, order_ref, created_at) FROM payment_transactions WHERE id = ?`, id)
}

// cardIsSum checks the card balances against their histories and returns the
// balance of the card of cardOK.
func (e *env) cardIsSum() int64 {
	e.t.Helper()
	if n := e.count(`SELECT COUNT(*) FROM virtual_cards c
		WHERE balance != (SELECT SUM(amount) FROM virtual_card_entries WHERE card_id = c.id)`); n != 0 {
		e.t.Fatal("card balance is not the sum of its lines")
	}
	return e.count("SELECT balance FROM virtual_cards WHERE id = 1")
}

const cardFull = 100_000_000

func (e *env) spend(user, key string, amount int64) error {
	return e.db.InTx(context.Background(), func(tx *sql.Tx) error {
		_, err := e.credits.Apply(context.Background(), tx, credit.Change{UserID: user, Amount: -amount, Reason: credit.ReasonChatbotQuestion, Key: key})
		return err
	})
}

func (e *env) history(user, query string) (items []map[string]any, next string) {
	e.t.Helper()
	w, out := e.api(user, "GET", "/v1/payments/transactions"+query, "")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		e.t.Fatal(w.Code, w.Header(), w.Body.String())
	}
	for _, i := range out["items"].([]any) {
		items = append(items, i.(map[string]any))
	}
	next, _ = out["nextCursor"].(string)
	return items, next
}

func TestTransactions_Contract(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	w, _ := e.api("u1", "GET", "/v1/payments/transactions", "")
	if got := strings.TrimSpace(w.Body.String()); got != `{"items":[],"nextCursor":null}` {
		t.Fatal(got)
	}
	_, page := e.buy("u1", reqA, "credit_300")
	e.payWith(page, cardNoFunds)
	e.payWith(page, cardOK)
	id := e.text("SELECT id FROM payment_transactions WHERE status = 'succeeded'")
	out, err := e.svc.Refund(t.Context(), id, "admin", "r1")
	if err != nil || out.Duplicate {
		t.Fatal(out, err)
	}
	// Selling off hides nothing (api.md §13.4).
	delete(e.flags, flags.Topup)
	items, next := e.history("u1", "")
	if len(items) != 3 || next != "" {
		t.Fatal(items, next)
	}
	failedID := e.text("SELECT id FROM payment_transactions WHERE status = 'failed'")
	want := []map[string]any{
		{"id": out.Line.ID, "kind": "refund", "amountVnd": -25000.0, "status": "succeeded", "failureCode": nil, "cardLast4": "0103", "credits": -300.0},
		{"id": id, "kind": "topup", "amountVnd": 25000.0, "status": "succeeded", "failureCode": nil, "cardLast4": "0103", "credits": 300.0},
		{"id": failedID, "kind": "topup", "amountVnd": 25000.0, "status": "failed", "failureCode": "insufficient_funds", "cardLast4": "0301", "credits": 300.0},
	}
	for i, m := range want {
		m["productId"], m["periodStart"], m["periodEnd"], m["createdAt"] = "credit_300", nil, nil, "2027-01-20T08:00:00Z"
		if len(items[i]) != len(m) {
			t.Fatal(items[i])
		}
		for k, v := range m {
			if got, ok := items[i][k]; !ok || got != v {
				t.Fatal(i, k, got, v)
			}
		}
	}
	if other, _ := e.history("u2", ""); len(other) != 0 {
		t.Fatal("another user sees", other)
	}
	if w, _ := e.api("", "GET", "/v1/payments/transactions", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	// The payment itself stays succeeded; the balance is the one now.
	p := e.status("u1", strings.TrimPrefix(e.text("SELECT order_ref FROM payment_transactions WHERE id = ?", id), "payment:"))
	if p["status"] != "succeeded" || p["creditBalance"] != 20.0 {
		t.Fatal(p)
	}
	// Credit history: the top up and its reversal (api.md §14.2).
	if n := e.count("SELECT COUNT(*) FROM credit_entries WHERE reason = 'refund' AND amount = -300 AND actor = 'admin' AND idempotency_key = 'refund:' || ?", id); n != 1 {
		t.Fatal("credit entry", n)
	}
	if logs := e.logs.text(); !strings.Contains(logs, "payment refunded") || strings.Contains(logs, "9999000000000103") {
		t.Fatal("log")
	}
}

func TestTransactions_PagingOverEqualTimesAndBadParameters(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	var want []string
	for i := range 5 {
		id := e.topUp("u1", fmt.Sprintf("5b7f3c0e-0d0a-4d0e-8a53-7a1d2c33b7%02d", i))
		want = append(want, id)
		e.topUp("u2", fmt.Sprintf("5b7f3c0e-0d0a-4d0e-8a53-7a1d2c33b7%02d", i))
	}
	slices.Reverse(want)
	var got []string
	query := "?limit=2"
	for range 3 {
		items, next := e.history("u1", query)
		for _, i := range items {
			got = append(got, i["id"].(string))
		}
		query = "?limit=2&cursor=" + next
		if next == "" {
			break
		}
	}
	if !slices.Equal(got, want) {
		t.Fatal(got, want)
	}
	if items, next := e.history("u1", "?limit=5"); len(items) != 5 || next != "" {
		t.Fatal("full page", len(items), next)
	}
	for _, q := range []string{"limit=0", "limit=51", "limit=x", "cursor=%21", "cursor=" + base64.RawURLEncoding.EncodeToString([]byte("0"))} {
		w, out := e.api("u1", "GET", "/v1/payments/transactions?"+q, "")
		if w.Code != 400 || out["error"].(map[string]any)["code"] != "invalid_parameter" {
			t.Error(q, w.Code, w.Body.String())
		}
	}
}

func TestRefund_TwiceAndInParallelRefundsOnce(t *testing.T) {
	e := newEnv(t, "u1")
	id := e.topUp("u1", reqA)
	before := e.line(id)
	var wg sync.WaitGroup
	results := make([]payment.Refunded, 20)
	for i := range results {
		wg.Go(func() {
			var err error
			if results[i], err = e.svc.Refund(context.Background(), id, "admin", "r"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	done := 0
	for _, r := range results {
		if !r.Duplicate {
			done++
		}
		if r.Line.ID != results[0].Line.ID || r.Line.Kind != payment.KindRefund || r.Line.AmountVND != -25000 {
			t.Fatal(r.Line)
		}
	}
	again, err := e.svc.Refund(t.Context(), id, "admin", "r")
	if done != 1 || err != nil || !again.Duplicate || again.Line.ID != results[0].Line.ID {
		t.Fatal(done, again, err)
	}
	if e.count("SELECT COUNT(*) FROM payment_transactions") != 2 || e.count("SELECT COUNT(*) FROM virtual_card_entries WHERE kind = 'refund'") != 1 ||
		e.count("SELECT COUNT(*) FROM credit_entries WHERE reason = 'refund'") != 1 {
		t.Fatal("not exactly one refund")
	}
	if e.cardIsSum() != cardFull || e.balance("u1") != 20 {
		t.Fatal("money", e.cardIsSum(), e.balance("u1"))
	}
	if after := e.line(id); after != before {
		t.Fatal("the old line changed", before, after)
	}
}

// refunded counts what a refund writes; all 0 when it was refused.
func (e *env) refunded() int64 {
	return e.count("SELECT (SELECT COUNT(*) FROM payment_transactions WHERE kind = 'refund') + " +
		"(SELECT COUNT(*) FROM virtual_card_entries WHERE kind = 'refund') + (SELECT COUNT(*) FROM credit_entries WHERE reason = 'refund')")
}

func TestRefund_WithoutEnoughCreditChangesNothing(t *testing.T) {
	e := newEnv(t, "u1")
	id := e.topUp("u1", reqA)
	if err := e.spend("u1", "chatbot:1", 21); err != nil { // 320 - 21 = 299, one short
		t.Fatal(err)
	}
	_, err := e.svc.Refund(t.Context(), id, "admin", "r")
	var short *credit.InsufficientError
	if !errors.As(err, &short) || short.Balance != 299 || short.Required != 300 {
		t.Fatal(err)
	}
	if e.refunded() != 0 || e.cardIsSum() != cardFull-25000 || e.balance("u1") != 299 {
		t.Fatal("something changed")
	}
}

func TestRefund_OnlyASuccessfulCharge(t *testing.T) {
	e := newEnv(t, "u1")
	_, page := e.buy("u1", reqA, "credit_300")
	e.payWith(page, cardDeclined)
	e.payWith(page, cardOK) // the same order then succeeds
	failed := e.text("SELECT id FROM payment_transactions WHERE status = 'failed'")
	ok := e.text("SELECT id FROM payment_transactions WHERE status = 'succeeded'")
	if _, err := e.svc.Refund(t.Context(), failed, "admin", "r"); !errors.Is(err, payment.ErrNotRefundable) {
		t.Fatal(err)
	}
	if _, err := e.svc.Refund(t.Context(), "nope", "admin", "r"); !errors.Is(err, payment.ErrTransactionNotFound) {
		t.Fatal(err)
	}
	if e.refunded() != 0 {
		t.Fatal("written")
	}
	out, err := e.svc.Refund(t.Context(), ok, "admin", "r")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Refund(t.Context(), out.Line.ID, "admin", "r"); !errors.Is(err, payment.ErrNotRefundable) {
		t.Fatal("refund of a refund", err)
	}
	// Already refunded: the failed line is still refused, the charge a duplicate.
	if _, err := e.svc.Refund(t.Context(), failed, "admin", "r"); !errors.Is(err, payment.ErrNotRefundable) {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{ok: true, failed: false, out.Line.ID: false} {
		d, err := e.svc.Transaction(t.Context(), id)
		if err != nil || d.Refunded() != want || d.Line.Refunded != want || d.Refund == nil || d.Charge == nil || d.Charge.ID != ok {
			t.Fatal(id, d, err)
		}
	}
	if _, err := e.svc.Transaction(t.Context(), "nope"); !errors.Is(err, payment.ErrTransactionNotFound) {
		t.Fatal(err)
	}
}

func TestRefund_DeletedAccountKeepsItsLinesAndTheCardAddsUp(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	kept := e.topUp("u1", reqA)
	given := e.topUp("u2", reqA)
	if _, err := e.svc.Refund(t.Context(), given, "admin", "r"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"u1", "u2"} {
		if ok, err := e.db.DeleteUser(t.Context(), u); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	if e.count("SELECT COUNT(*) FROM payment_transactions WHERE user_id IS NULL") != 3 || e.cardIsSum() != cardFull-25000 {
		t.Fatal("lines or balance", e.cardIsSum())
	}
	// The credit went with the account, so there is nothing to take back.
	if _, err := e.svc.Refund(t.Context(), kept, "admin", "r"); !errors.Is(err, payment.ErrAccountGone) {
		t.Fatal(err)
	}
	if out, err := e.svc.Refund(t.Context(), given, "admin", "r"); err != nil || !out.Duplicate {
		t.Fatal(out, err)
	}
	if e.cardIsSum() != cardFull-25000 {
		t.Fatal(e.cardIsSum())
	}
	if items, _ := e.history("u1", ""); len(items) != 0 {
		t.Fatal(items)
	}
}

func TestRefund_RacingWithSpendingTheCredit(t *testing.T) {
	for i := range 20 {
		e := newEnv(t, "u1")
		id := e.topUp("u1", reqA)
		var wg sync.WaitGroup
		var refundErr, spendErr error
		wg.Go(func() { _, refundErr = e.svc.Refund(context.Background(), id, "admin", "r") })
		wg.Go(func() { spendErr = e.spend("u1", "chatbot:1", 100) }) // 320: room for one of the two
		wg.Wait()
		var short *credit.InsufficientError
		switch {
		case refundErr == nil && errors.As(spendErr, &short):
			if e.balance("u1") != 20 || e.cardIsSum() != cardFull || e.refunded() != 3 {
				t.Fatal(i, "after refund", e.balance("u1"), e.cardIsSum())
			}
		case spendErr == nil && errors.As(refundErr, &short):
			if e.balance("u1") != 220 || e.cardIsSum() != cardFull-25000 || e.refunded() != 0 {
				t.Fatal(i, "after spending", e.balance("u1"), e.cardIsSum())
			}
		default:
			t.Fatal(i, refundErr, spendErr)
		}
	}
}

func TestTransactions_AllAccountsFilters(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	e.topUp("u1", reqA)
	_, page := e.buy("u1", reqB, "credit_300")
	e.payWith(page, cardDeclined)
	id := e.topUp("u2", reqA)
	if _, err := e.svc.Refund(t.Context(), id, "admin", "r"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		user, status, want string
	}{
		{"", "", "refund:u2 topup:u2+ topup:u1! topup:u1"},
		{"u1", "", "topup:u1! topup:u1"},
		{"", payment.TransactionSucceeded, "refund:u2 topup:u2+ topup:u1"},
		{"", payment.TransactionFailed, "topup:u1!"},
		{"u1", payment.TransactionSucceeded, "topup:u1"},
		{"u2", payment.TransactionFailed, ""},
		{"nobody", "", ""},
	} {
		rows, next, err := e.svc.Transactions(t.Context(), tc.user, tc.status, 0, 10)
		if err != nil || next != 0 {
			t.Fatal(next, err)
		}
		var got []string
		for _, r := range rows {
			s := r.Kind + ":" + r.UserID
			if r.Status == payment.TransactionFailed {
				s += "!"
			}
			if r.Refunded && r.Kind != payment.KindRefund {
				s += "+"
			}
			if r.Email != r.UserID+"@example.com" {
				t.Error("email", r.Email)
			}
			got = append(got, s)
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%q %q: %v, want %q", tc.user, tc.status, got, tc.want)
		}
	}
	// The cursor keeps the filter.
	first, next, err := e.svc.Transactions(t.Context(), "u1", "", 0, 1)
	if err != nil || len(first) != 1 || next != first[0].Seq {
		t.Fatal(first, next, err)
	}
	older, next, err := e.svc.Transactions(t.Context(), "u1", "", next, 1)
	if err != nil || len(older) != 1 || next != 0 || older[0].UserID != "u1" || older[0].Status != payment.TransactionSucceeded {
		t.Fatal(older, next, err)
	}
}

var _ payment.Repository = (*db.DB)(nil)

// Each tab of the app reads one type, and a refund stays with what it took back.
func TestTransactions_ByType(t *testing.T) {
	e := newEnv(t, "u1")
	e.flags[flags.Subscription] = true
	topUp := e.topUp("u1", reqA)
	_, page := e.buy("u1", reqB, "monthly")
	e.payWith(page, cardOK)
	plan := e.text("SELECT id FROM payment_transactions WHERE kind = 'subscription_purchase'")
	refunds := map[string]string{}
	for _, id := range []string{topUp, plan} {
		out, err := e.svc.Refund(t.Context(), id, "admin", "r1")
		if err != nil {
			t.Fatal(err)
		}
		refunds[id] = out.Line.ID
	}
	ids := func(items []map[string]any) (out []string) {
		for _, i := range items {
			out = append(out, i["id"].(string))
		}
		return out
	}
	for query, want := range map[string][]string{
		"?type=topup":        {refunds[topUp], topUp},
		"?type=subscription": {refunds[plan], plan},
		"":                   {refunds[plan], refunds[topUp], plan, topUp},
	} {
		if items, next := e.history("u1", query); !slices.Equal(ids(items), want) || next != "" {
			t.Errorf("%q: %v next=%q, want %v", query, ids(items), next, want)
		}
	}
	// The cursor goes on inside the type.
	first, next := e.history("u1", "?type=topup&limit=1")
	second, end := e.history("u1", "?type=topup&limit=1&cursor="+next)
	if got := append(ids(first), ids(second)...); !slices.Equal(got, []string{refunds[topUp], topUp}) || end != "" {
		t.Error(got, end)
	}
	if w, out := e.api("u1", "GET", "/v1/payments/transactions?type=refund", ""); w.Code != 400 {
		t.Error(w.Code, out)
	}
}
