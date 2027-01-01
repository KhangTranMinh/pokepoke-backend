package transactions_test

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
)

// start is the balance of a new virtual card.
const start = int64(100_000_000)

func TestTransactions_ListFiltersAndKeepsThem(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	server.MustContain(t, e.Get(t, c, "/admin/money/transactions"), `href="/admin/money/transactions" class="active"`, "No transactions.", "No real money")
	seed.Sale(t, e, seed.SaleA, payment.TransactionSucceeded)
	seed.Sale(t, e, seed.SaleB, payment.TransactionFailed)

	body := e.Get(t, c, "/admin/money/transactions")
	server.MustContain(t, body, "a***@example.com", "credit_300", "25.000đ", "card_declined", "0103", seed.SaleA, seed.SaleB, "?status=failed")
	if strings.Contains(body, "ash.ketchum") || strings.Contains(body, "Older transactions") {
		t.Error("whole email, or a paging link on one page")
	}
	body = e.Get(t, c, "/admin/money/transactions?status=failed&user="+seed.FlagUser)
	server.MustContain(t, body, seed.SaleB, "a***@example.com</strong> only", "status=failed&amp;user="+seed.FlagUser)
	if strings.Contains(body, "id="+seed.SaleA) {
		t.Error("the status filter lets a succeeded line through")
	}

	// The email is posted and only the user id reaches the URL.
	code, _, loc := e.CreditPost(c, token, "/admin/money/transactions/find", "email", "ash.ketchum@example.com", "status", "failed")
	if code != http.StatusSeeOther || loc != "/admin/money/transactions?status=failed&user="+seed.FlagUser {
		t.Fatal(code, loc)
	}
	code, body, _ = e.CreditPost(c, token, "/admin/money/transactions/find", "email", "nobody@example.com")
	if code != http.StatusNotFound {
		t.Fatal(code)
	}
	server.MustContain(t, body, "No account has exactly this email.")
	if code, _, _ := e.CreditPost(c, "wrong", "/admin/money/transactions/find", "email", "ash.ketchum@example.com"); code != http.StatusForbidden {
		t.Error("without CSRF:", code)
	}
	if strings.Contains(e.Stdout.String(), "ash.ketchum") {
		t.Error("email in the log")
	}
	for _, p := range []string{"/admin/money/transactions?user=nobody", "/admin/money/transactions?id=nope"} {
		if rec := e.Do(http.MethodGet, p, nil, server.Cookie(c)); rec.Code != http.StatusNotFound {
			t.Error(p, rec.Code)
		}
	}
	if rec := e.Do(http.MethodGet, "/admin/money/transactions", nil); rec.Code != http.StatusSeeOther {
		t.Error("without a session:", rec.Code)
	}
}

func TestTransactions_PagesKeepFiltersAndPosition(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	for i := range admin.PageSize + 1 {
		seed.Sale(t, e, fmt.Sprintf("00000000-0000-7000-8000-%012d", i), payment.TransactionFailed)
	}
	first := "00000000-0000-7000-8000-000000000000"
	view := "?status=failed&user=" + seed.FlagUser
	body := e.Get(t, c, "/admin/money/transactions"+view)
	server.MustContain(t, body, "Older transactions", "before=2&amp;status=failed&amp;user="+seed.FlagUser)
	if strings.Contains(body, first) || strings.Contains(body, "Newest transactions") {
		t.Fatal("first page")
	}
	older := "?before=2&status=failed&user=" + seed.FlagUser
	body = e.Get(t, c, "/admin/money/transactions"+older)
	server.MustContain(t, body, "Newest transactions", "before=2&amp;id="+first+"&amp;status=failed")
	body = e.Get(t, c, "/admin/money/transactions"+older+"&id="+first)
	server.MustContain(t, body, `href="/admin/money/transactions?before=2&amp;status=failed&amp;user=`+seed.FlagUser+`"`, "nothing to refund")
	if strings.Contains(body, "Review refund") {
		t.Error("a failed payment can be refunded")
	}
}

func TestTransactions_RefundTakesTwoStepsAndHappensOnce(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	seed.Sale(t, e, seed.SaleA, payment.TransactionSucceeded)
	body := e.Get(t, c, "/admin/money/transactions?status=succeeded&id="+seed.SaleA)
	server.MustContain(t, body, "Review refund", "(credit 320)", `name="status" value="succeeded"`, "ending 0103", "order payment:"+seed.SaleA)

	form := []string{"id", seed.SaleA, "status", "succeeded"}
	code, body, _ := e.CreditPost(c, token, "/admin/money/transactions", form...)
	if code != http.StatusOK {
		t.Fatal(code, body)
	}
	server.MustContain(t, body, "Refund 25.000đ (credit_300)", "99.975.000đ", "<strong>100.000.000đ</strong>", "<strong>20</strong>",
		`action="/admin/money/transactions/apply"`, `href="/admin/money/transactions?id=`+seed.SaleA+`&amp;status=succeeded"`)
	if e.CardBalance(t, 1) != start-25_000 {
		t.Fatal("review refunded")
	}
	apply := append(form, "nonce", server.NonceField.FindStringSubmatch(body)[1])

	// Submitted twice at once.
	locs := make([]string, 2)
	var wg sync.WaitGroup
	for i := range locs {
		wg.Go(func() { _, _, locs[i] = e.CreditPost(c, token, "/admin/money/transactions/apply", apply...) })
	}
	wg.Wait()
	got := strings.Join(locs, " ")
	for _, want := range []string{"done=saved&id=" + seed.SaleA + "&status=succeeded", "done=duplicate&id=" + seed.SaleA} {
		if !strings.Contains(got, want) {
			t.Error(got)
		}
	}
	// Again after a restart, which forgets the runs in RAM (and the sessions).
	e.Restart(t)
	c = e.Login(t)
	token = e.CSRF(t, c)
	_, _, loc := e.CreditPost(c, token, "/admin/money/transactions/apply", apply...)
	if !strings.Contains(loc, "done=duplicate") || e.CardBalance(t, 1) != start {
		t.Fatal(loc, e.CardBalance(t, 1))
	}
	body = e.Get(t, c, loc)
	server.MustContain(t, body, "nothing was changed a second time", "Refunded on", "see the refund line", ">refunded<")
	if strings.Contains(body, "Review refund") {
		t.Error("offered again")
	}
	_, body, _ = e.CreditPost(c, token, "/admin/money/transactions", form...)
	server.MustContain(t, body, "already been refunded")

	list := e.Get(t, c, "/admin/money/transactions")
	server.MustContain(t, list, ">refunded<", ">refund<", "-25.000đ", "-300")
	server.MustContain(t, e.Get(t, c, "/admin/money/credit?user="+seed.FlagUser), `<span class="pill info">refund</span>`, "Refund of transaction "+seed.SaleA)
	server.MustContain(t, e.Get(t, c, "/admin/money/cards?id=1"), "Refund credit_300", ">refund<", "+25.000đ")
	rows, _, err := e.Cfg.Transactions.Transactions(t.Context(), "", "", 0, 10)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	server.MustContain(t, e.Get(t, c, "/admin/money/transactions?id="+rows[0].ID), "is the refund of", "this payment")
	if !strings.Contains(e.Stdout.String(), "payment refunded") {
		t.Error("not logged")
	}
}

func TestTransactions_RefundIsRefusedWithoutCreditOrAccount(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	seed.Sale(t, e, seed.SaleA, payment.TransactionSucceeded)
	seed.Sale(t, e, seed.SaleB, payment.TransactionFailed)
	_, body, _ := e.CreditPost(c, token, "/admin/money/transactions", "id", seed.SaleA)
	apply := []string{"id", seed.SaleA, "nonce", server.NonceField.FindStringSubmatch(body)[1]}

	// The credit is spent between the two steps.
	credits := e.Cfg.Credits.(*credit.Service)
	if err := e.DB.InTx(t.Context(), func(tx *sql.Tx) error {
		_, err := credits.Apply(t.Context(), tx, credit.Change{UserID: seed.FlagUser, Amount: -100, Reason: credit.ReasonChatbotQuestion, Key: "chatbot:1"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for path, kv := range map[string][]string{"/admin/money/transactions/apply": apply, "/admin/money/transactions": {"id", seed.SaleA}} {
		code, body, _ := e.CreditPost(c, token, path, kv...)
		if code != http.StatusBadRequest {
			t.Fatal(path, code)
		}
		server.MustContain(t, body, "the balance is 220 and 300 is needed", "Nothing was changed")
	}
	for path, kv := range map[string][]string{"/admin/money/transactions": {"id", seed.SaleB}, "/admin/money/transactions/apply": {"id", seed.SaleB, "nonce", apply[3]}} {
		code, body, _ := e.CreditPost(c, token, path, kv...)
		if code != http.StatusBadRequest {
			t.Fatal(path, code)
		}
		server.MustContain(t, body, "can not be refunded")
	}
	for name, tc := range map[string]struct {
		token string
		kv    []string
		code  int
	}{
		"no CSRF":   {"wrong", apply, http.StatusForbidden},
		"bad nonce": {token, []string{"id", seed.SaleA, "nonce", "x"}, http.StatusBadRequest},
		"unknown":   {token, []string{"id", "nope", "nonce", apply[3]}, http.StatusNotFound},
	} {
		if code, _, _ := e.CreditPost(c, tc.token, "/admin/money/transactions/apply", tc.kv...); code != tc.code {
			t.Error(name, code)
		}
	}
	if ok, err := e.DB.DeleteUser(t.Context(), seed.FlagUser); err != nil || !ok {
		t.Fatal(ok, err)
	}
	server.MustContain(t, e.Get(t, c, "/admin/money/transactions?id="+seed.SaleA), "The account was deleted", "deleted account")
	if code, _, _ := e.CreditPost(c, token, "/admin/money/transactions/apply", apply...); code != http.StatusBadRequest {
		t.Error("deleted account:", code)
	}
	if e.CardBalance(t, 1) != start-25_000 {
		t.Error("balance", e.CardBalance(t, 1))
	}
}

func TestTransactions_RefundOfAPlanSaysItEnds(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	seed.Plan(t, e)
	rows, _, err := e.Cfg.Transactions.Transactions(t.Context(), "", "", 0, 10)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	id := rows[0].ID
	server.MustContain(t, e.Get(t, c, "/admin/money/transactions?id="+id), "subscription_purchase", "Period:", "the plan ends now")
	code, body, _ := e.CreditPost(c, token, "/admin/money/transactions", "id", id)
	if code != http.StatusOK {
		t.Fatal(code, body)
	}
	server.MustContain(t, body, "Refund 99.000đ (monthly)", "ends now")
	code, _, loc := e.CreditPost(c, token, "/admin/money/transactions/apply", "id", id, "nonce", server.NonceField.FindStringSubmatch(body)[1])
	if code != http.StatusSeeOther || !strings.Contains(loc, "done=saved") {
		t.Fatal(code, loc)
	}
	server.MustContain(t, e.Get(t, c, "/admin/money/subscriptions?user="+seed.FlagUser), ">expired<")
}
