package admin

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/payment"
)

// buyPlan pays a monthly plan for flagUser with card 1 through the service.
func (e *env) buyPlan(t *testing.T) {
	t.Helper()
	svc := e.dash.cfg.Subscriptions.(*payment.Service)
	out, _, err := svc.Create(t.Context(), flagUser, "5b7f3c0e-0d0a-4d0e-8a53-7a1d2c33b7a1", payment.PlanMonthly)
	if err != nil {
		t.Fatal(err)
	}
	p, ok, err := e.db.Payment(t.Context(), out.Payment.ID)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := svc.PayWithCard(t.Context(), p, 0, payment.Details{
		Number: "9999000000000103", Holder: "TEST SUCCESS", Expiry: "12/40", CVV: "123",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSubscriptions_ListDetailFiltersAndEmail(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	token := e.csrf(t, c)
	mustContain(t, e.get(t, c, "/admin/subscriptions"), `href="/admin/subscriptions" class="active"`, "No subscriptions.", "No test accounts.", "No real money")
	// An account without a plan can be opened and marked.
	mustContain(t, e.get(t, c, "/admin/subscriptions?user="+flagUser), "never had a plan", "No paid periods.", "Review: mark as test account")
	e.buyPlan(t)

	body := e.get(t, c, "/admin/subscriptions")
	mustContain(t, body, "a***@example.com", "monthly", ">active<", "0103", "user="+flagUser)
	if strings.Contains(body, "ash.ketchum") {
		t.Error("whole email")
	}
	mustContain(t, e.get(t, c, "/admin/subscriptions?status=active&plan=monthly"), "status=active&amp;user="+flagUser)
	for _, q := range []string{"?status=expired", "?plan=yearly", "?test=1", "?page=2"} {
		mustContain(t, e.get(t, c, "/admin/subscriptions"+q), "No subscriptions.")
	}
	body = e.get(t, c, "/admin/subscriptions?status=active&page=3&user="+flagUser)
	mustContain(t, body, `href="/admin/subscriptions?page=3&amp;status=active"`, "Paid periods", "payment:", "ending 0103", "/admin/transactions?user="+flagUser)

	code, _, loc := e.creditPost(c, token, "/admin/subscriptions/find", "email", "ash.ketchum@example.com", "plan", "monthly")
	if code != http.StatusSeeOther || loc != "/admin/subscriptions?plan=monthly&user="+flagUser {
		t.Fatal(code, loc)
	}
	code, body, _ = e.creditPost(c, token, "/admin/subscriptions/find", "email", "nobody@example.com")
	if code != http.StatusNotFound {
		t.Fatal(code)
	}
	mustContain(t, body, "No account has exactly this email.")
	for _, p := range []string{"/admin/subscriptions/find", "/admin/subscriptions", "/admin/subscriptions/apply"} {
		if code, _, _ := e.creditPost(c, "wrong", p, "user", flagUser, "value", "on"); code != http.StatusForbidden {
			t.Error("without CSRF:", p, code)
		}
	}
	if rec := e.do(http.MethodGet, "/admin/subscriptions?user=nobody", nil, cookie(c)); rec.Code != http.StatusNotFound {
		t.Error(rec.Code)
	}
	if rec := e.do(http.MethodGet, "/admin/subscriptions", nil); rec.Code != http.StatusSeeOther {
		t.Error("without a session:", rec.Code)
	}
	if strings.Contains(e.stdout.String(), "ash.ketchum") {
		t.Error("email in the log")
	}
}

func TestSubscriptions_TestSwitchTakesTwoStepsAndHappensOnce(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	token := e.csrf(t, c)
	marked := func() bool {
		on, err := e.db.TestAccount(t.Context(), flagUser)
		if err != nil {
			t.Fatal(err)
		}
		return on
	}
	form := []string{"user", flagUser, "value", "on", "status", "active"}
	code, body, _ := e.creditPost(c, token, "/admin/subscriptions", form...)
	if code != http.StatusOK || marked() {
		t.Fatal("review wrote", code, body)
	}
	mustContain(t, body, "as a test account", `action="/admin/subscriptions/apply"`)
	if code, _, _ := e.creditPost(c, token, "/admin/subscriptions/apply", form...); code != http.StatusBadRequest || marked() {
		t.Fatal("without nonce", code)
	}
	apply := append(form, "nonce", nonceField.FindStringSubmatch(body)[1])
	locs := make([]string, 2)
	var wg sync.WaitGroup
	for i := range locs {
		wg.Go(func() { _, _, locs[i] = e.creditPost(c, token, "/admin/subscriptions/apply", apply...) })
	}
	wg.Wait()
	got := strings.Join(locs, " ")
	if !marked() || !strings.Contains(got, "done=saved&status=active&user="+flagUser) || !strings.Contains(got, "done=duplicate") {
		t.Fatal(got)
	}
	mustContain(t, e.get(t, c, "/admin/subscriptions?user="+flagUser), "Review: make a normal account", "A test account:")
	mustContain(t, e.get(t, c, "/admin/subscriptions"), "a***@example.com", ">admin<")
	_, body, _ = e.creditPost(c, token, "/admin/subscriptions", form...)
	mustContain(t, body, "already was so")

	_, body, _ = e.creditPost(c, token, "/admin/subscriptions", "user", flagUser, "value", "off")
	_, _, loc := e.creditPost(c, token, "/admin/subscriptions/apply", "user", flagUser, "value", "off",
		"nonce", nonceField.FindStringSubmatch(body)[1])
	if marked() || !strings.Contains(loc, "done=saved") {
		t.Fatal(loc)
	}
	if code, _, _ := e.creditPost(c, token, "/admin/subscriptions", "user", flagUser, "value", "maybe"); code != http.StatusBadRequest {
		t.Error(code)
	}
	if !strings.Contains(e.stdout.String(), "test account changed") {
		t.Error("not logged")
	}
}

func TestTransactions_RefundOfAPlanSaysItEnds(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	token := e.csrf(t, c)
	e.buyPlan(t)
	rows, _, err := e.dash.cfg.Transactions.Transactions(t.Context(), "", "", 0, 10)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	id := rows[0].ID
	mustContain(t, e.get(t, c, "/admin/transactions?id="+id), "subscription_purchase", "Period:", "the plan ends now")
	code, body, _ := e.creditPost(c, token, "/admin/transactions", "id", id)
	if code != http.StatusOK {
		t.Fatal(code, body)
	}
	mustContain(t, body, "Refund 99.000đ (monthly)", "ends now")
	code, _, loc := e.creditPost(c, token, "/admin/transactions/apply", "id", id, "nonce", nonceField.FindStringSubmatch(body)[1])
	if code != http.StatusSeeOther || !strings.Contains(loc, "done=saved") {
		t.Fatal(code, loc)
	}
	mustContain(t, e.get(t, c, "/admin/subscriptions?user="+flagUser), ">expired<")
}
