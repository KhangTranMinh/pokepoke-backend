package admin

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// sale writes what a payment of 300 credit leaves behind (card, credit,
// history) for flagUser and returns the id of the history line. status "failed"
// writes only the history line.
func (e *env) sale(t *testing.T, id, status string) string {
	t.Helper()
	ctx := context.Background()
	credits := e.dash.cfg.Credits.(*credit.Service)
	line := db.PaymentTransaction{
		ID: id, UserID: flagUser, Kind: payment.KindTopUpPurchase, ProductID: "credit_300", AmountVND: 25_000, Status: status,
		CardID: 1, CardLast4: "0103", Credits: 300, OrderRef: "payment:" + id, CreatedAt: e.clk.Now().UnixMilli(),
	}
	if status == payment.TransactionSucceeded {
		e.pay25(t, line.OrderRef)
	} else {
		line.FailureCode = "card_declined"
	}
	err := e.db.InTx(ctx, func(tx *sql.Tx) error {
		if status == payment.TransactionSucceeded {
			if _, err := credits.Apply(ctx, tx, credit.Change{UserID: flagUser, Amount: 300, Reason: credit.ReasonTopup, Key: line.OrderRef}); err != nil {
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

func (e *env) pay25(t *testing.T, order string) {
	t.Helper()
	gw := payment.NewFake(e.db, e.clk, e.dash.cfg.Log)
	err := e.db.InTx(context.Background(), func(tx *sql.Tx) error {
		_, err := gw.Charge(t.Context(), tx, payment.Charge{CardID: 1, Amount: 25_000, Order: order, Key: order, UserID: flagUser, Product: "credit_300"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

const (
	saleA = "00000000-0000-7000-8000-00000000000a"
	saleB = "00000000-0000-7000-8000-00000000000b"
	start = int64(100_000_000)
)

func TestTransactions_ListFiltersAndKeepsThem(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	token := e.csrf(t, c)
	mustContain(t, e.get(t, c, "/admin/transactions"), `href="/admin/transactions" class="active"`, "No transactions.", "No real money")
	e.sale(t, saleA, payment.TransactionSucceeded)
	e.sale(t, saleB, payment.TransactionFailed)

	body := e.get(t, c, "/admin/transactions")
	mustContain(t, body, "a***@example.com", "credit_300", "25.000đ", "card_declined", "0103", saleA, saleB, "?status=failed")
	if strings.Contains(body, "ash.ketchum") || strings.Contains(body, "Older transactions") {
		t.Error("whole email, or a paging link on one page")
	}
	body = e.get(t, c, "/admin/transactions?status=failed&user="+flagUser)
	mustContain(t, body, saleB, "a***@example.com</strong> only", "status=failed&amp;user="+flagUser)
	if strings.Contains(body, "id="+saleA) {
		t.Error("the status filter lets a succeeded line through")
	}

	// The email is posted and only the user id reaches the URL.
	code, _, loc := e.creditPost(c, token, "/admin/transactions/find", "email", "ash.ketchum@example.com", "status", "failed")
	if code != http.StatusSeeOther || loc != "/admin/transactions?status=failed&user="+flagUser {
		t.Fatal(code, loc)
	}
	code, body, _ = e.creditPost(c, token, "/admin/transactions/find", "email", "nobody@example.com")
	if code != http.StatusNotFound {
		t.Fatal(code)
	}
	mustContain(t, body, "No account has exactly this email.")
	if code, _, _ := e.creditPost(c, "wrong", "/admin/transactions/find", "email", "ash.ketchum@example.com"); code != http.StatusForbidden {
		t.Error("without CSRF:", code)
	}
	if strings.Contains(e.stdout.String(), "ash.ketchum") {
		t.Error("email in the log")
	}
	for _, p := range []string{"/admin/transactions?user=nobody", "/admin/transactions?id=nope"} {
		if rec := e.do(http.MethodGet, p, nil, cookie(c)); rec.Code != http.StatusNotFound {
			t.Error(p, rec.Code)
		}
	}
	if rec := e.do(http.MethodGet, "/admin/transactions", nil); rec.Code != http.StatusSeeOther {
		t.Error("without a session:", rec.Code)
	}
}

func TestTransactions_PagesKeepFiltersAndPosition(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	for i := range PageSize + 1 {
		e.sale(t, fmt.Sprintf("00000000-0000-7000-8000-%012d", i), payment.TransactionFailed)
	}
	first := "00000000-0000-7000-8000-000000000000"
	view := "?status=failed&user=" + flagUser
	body := e.get(t, c, "/admin/transactions"+view)
	mustContain(t, body, "Older transactions", "before=2&amp;status=failed&amp;user="+flagUser)
	if strings.Contains(body, first) || strings.Contains(body, "Newest transactions") {
		t.Fatal("first page")
	}
	older := "?before=2&status=failed&user=" + flagUser
	body = e.get(t, c, "/admin/transactions"+older)
	mustContain(t, body, "Newest transactions", "before=2&amp;id="+first+"&amp;status=failed")
	body = e.get(t, c, "/admin/transactions"+older+"&id="+first)
	mustContain(t, body, `href="/admin/transactions?before=2&amp;status=failed&amp;user=`+flagUser+`"`, "nothing to refund")
	if strings.Contains(body, "Review refund") {
		t.Error("a failed payment can be refunded")
	}
}

func TestTransactions_RefundTakesTwoStepsAndHappensOnce(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	token := e.csrf(t, c)
	e.sale(t, saleA, payment.TransactionSucceeded)
	body := e.get(t, c, "/admin/transactions?status=succeeded&id="+saleA)
	mustContain(t, body, "Review refund", "(credit 320)", `name="status" value="succeeded"`, "ending 0103", "order payment:"+saleA)

	form := []string{"id", saleA, "status", "succeeded"}
	code, body, _ := e.creditPost(c, token, "/admin/transactions", form...)
	if code != http.StatusOK {
		t.Fatal(code, body)
	}
	mustContain(t, body, "Refund 25.000đ (credit_300)", "99.975.000đ", "<strong>100.000.000đ</strong>", "<strong>20</strong>",
		`action="/admin/transactions/apply"`, `href="/admin/transactions?id=`+saleA+`&amp;status=succeeded"`)
	if e.cardBalance(t, 1) != start-25_000 {
		t.Fatal("review refunded")
	}
	apply := append(form, "nonce", nonceField.FindStringSubmatch(body)[1])

	// Submitted twice at once.
	locs := make([]string, 2)
	var wg sync.WaitGroup
	for i := range locs {
		wg.Go(func() { _, _, locs[i] = e.creditPost(c, token, "/admin/transactions/apply", apply...) })
	}
	wg.Wait()
	got := strings.Join(locs, " ")
	for _, want := range []string{"done=saved&id=" + saleA + "&status=succeeded", "done=duplicate&id=" + saleA} {
		if !strings.Contains(got, want) {
			t.Error(got)
		}
	}
	// Again after a restart, which forgets the runs in RAM.
	e.dash.refundRuns = onceRuns{}
	_, _, loc := e.creditPost(c, token, "/admin/transactions/apply", apply...)
	if !strings.Contains(loc, "done=duplicate") || e.cardBalance(t, 1) != start {
		t.Fatal(loc, e.cardBalance(t, 1))
	}
	body = e.get(t, c, loc)
	mustContain(t, body, "nothing was changed a second time", "Refunded on", "see the refund line", ">refunded<")
	if strings.Contains(body, "Review refund") {
		t.Error("offered again")
	}
	_, body, _ = e.creditPost(c, token, "/admin/transactions", form...)
	mustContain(t, body, "already been refunded")

	list := e.get(t, c, "/admin/transactions")
	mustContain(t, list, ">refunded<", ">refund<", "-25.000đ", "-300")
	mustContain(t, e.get(t, c, "/admin/credit?user="+flagUser), `<span class="pill info">refund</span>`, "Refund of transaction "+saleA)
	mustContain(t, e.get(t, c, "/admin/cards?id=1"), "Refund credit_300", ">refund<", "+25.000đ")
	rows, _, err := e.dash.cfg.Transactions.Transactions(t.Context(), "", "", 0, 10)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	mustContain(t, e.get(t, c, "/admin/transactions?id="+rows[0].ID), "is the refund of", "this payment")
	if !strings.Contains(e.stdout.String(), "payment refunded") {
		t.Error("not logged")
	}
}

func TestTransactions_RefundIsRefusedWithoutCreditOrAccount(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	token := e.csrf(t, c)
	e.sale(t, saleA, payment.TransactionSucceeded)
	e.sale(t, saleB, payment.TransactionFailed)
	_, body, _ := e.creditPost(c, token, "/admin/transactions", "id", saleA)
	apply := []string{"id", saleA, "nonce", nonceField.FindStringSubmatch(body)[1]}

	// The credit is spent between the two steps.
	credits := e.dash.cfg.Credits.(*credit.Service)
	if err := e.db.InTx(t.Context(), func(tx *sql.Tx) error {
		_, err := credits.Apply(t.Context(), tx, credit.Change{UserID: flagUser, Amount: -100, Reason: credit.ReasonChatQuestion, Key: "chat:1"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for path, kv := range map[string][]string{"/admin/transactions/apply": apply, "/admin/transactions": {"id", saleA}} {
		code, body, _ := e.creditPost(c, token, path, kv...)
		if code != http.StatusBadRequest {
			t.Fatal(path, code)
		}
		mustContain(t, body, "the balance is 220 and 300 is needed", "Nothing was changed")
	}
	for path, kv := range map[string][]string{"/admin/transactions": {"id", saleB}, "/admin/transactions/apply": {"id", saleB, "nonce", apply[3]}} {
		code, body, _ := e.creditPost(c, token, path, kv...)
		if code != http.StatusBadRequest {
			t.Fatal(path, code)
		}
		mustContain(t, body, "can not be refunded")
	}
	for name, tc := range map[string]struct {
		token string
		kv    []string
		code  int
	}{
		"no CSRF":   {"wrong", apply, http.StatusForbidden},
		"bad nonce": {token, []string{"id", saleA, "nonce", "x"}, http.StatusBadRequest},
		"unknown":   {token, []string{"id", "nope", "nonce", apply[3]}, http.StatusNotFound},
	} {
		if code, _, _ := e.creditPost(c, tc.token, "/admin/transactions/apply", tc.kv...); code != tc.code {
			t.Error(name, code)
		}
	}
	if ok, err := e.db.DeleteUser(t.Context(), flagUser); err != nil || !ok {
		t.Fatal(ok, err)
	}
	mustContain(t, e.get(t, c, "/admin/transactions?id="+saleA), "The account was deleted", "deleted account")
	if code, _, _ := e.creditPost(c, token, "/admin/transactions/apply", apply...); code != http.StatusBadRequest {
		t.Error("deleted account:", code)
	}
	if e.cardBalance(t, 1) != start-25_000 {
		t.Error("balance", e.cardBalance(t, 1))
	}
}
