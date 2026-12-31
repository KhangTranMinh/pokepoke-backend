package payment_test

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
)

// newPlanEnv is newEnv with plans on sale.
func newPlanEnv(t *testing.T, users ...string) *env {
	t.Helper()
	e := newEnv(t, users...)
	e.flags[flags.Subscription] = true
	return e
}

var requests = struct {
	sync.Mutex
	n int
}{}

func nextRequest() string {
	requests.Lock()
	defer requests.Unlock()
	requests.n++
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", requests.n)
}

// subscribe buys plan with c and returns the payment id.
func (e *env) subscribe(user, plan string, c card) string {
	e.t.Helper()
	id, page := e.buy(user, nextRequest(), plan)
	e.payWith(page, c)
	if s := e.status(user, id)["status"]; s != "succeeded" {
		e.t.Fatal("not paid", s)
	}
	return id
}

func (e *env) test(user string, on bool) {
	e.t.Helper()
	if _, err := e.svc.SetTestAccount(e.t.Context(), user, on, "admin", "r"); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) renew() payment.Renewals {
	e.t.Helper()
	n, err := e.svc.RenewSubscriptions(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) at(when string) {
	e.t.Helper()
	t, err := time.Parse(time.RFC3339, when)
	if err != nil {
		e.t.Fatal(err)
	}
	e.clk.add(t.Sub(e.clk.Now()))
}

// plan is the subscription of user as GET /v1/payments/subscription shows it.
func (e *env) plan(user string) map[string]any {
	e.t.Helper()
	w, out := e.api(user, "GET", "/v1/payments/subscription", "")
	if w.Code != 200 {
		e.t.Fatal(w.Code, w.Body.String())
	}
	s, _ := out["subscription"].(map[string]any)
	return s
}

func (e *env) wantPlan(user, plan, status, start, end string) map[string]any {
	e.t.Helper()
	s := e.plan(user)
	if s == nil || s["planId"] != plan || s["status"] != status || s["currentPeriodStart"] != start || s["currentPeriodEnd"] != end {
		e.t.Fatal("plan", s, "want", plan, status, start, end)
	}
	return s
}

// charges counts the successful card charges and checks the card histories
// against the transactions: one succeeded line per charge.
func (e *env) charges() int64 {
	e.t.Helper()
	n := e.count("SELECT COUNT(*) FROM virtual_card_entries WHERE kind = 'charge' AND status = 'succeeded'")
	if m := e.count("SELECT COUNT(*) FROM payment_transactions WHERE status = 'succeeded' AND kind != 'refund'"); m != n {
		e.t.Fatal("card charges", n, "transactions", m)
	}
	e.cardIsSum()
	return n
}

func (e *env) events(name string) int64 {
	e.t.Helper()
	return e.count("SELECT COUNT(*) FROM events WHERE name = ?", name)
}

func errorCode(out map[string]any) any {
	d, _ := out["error"].(map[string]any)
	return d["code"]
}

func (e *env) wantError(user, method, path, body string, status int, code string) {
	e.t.Helper()
	w, out := e.api(user, method, path, body)
	if w.Code != status || errorCode(out) != code {
		e.t.Fatal(method, path, body, w.Code, w.Body.String())
	}
}

func TestPeriods_CountedFromTheAnchor(t *testing.T) {
	// The clock is real calendar: buy on 31 January, 09:30:15.
	for _, c := range []struct {
		name, start, plan string
		ends              []string
	}{
		{"day 31", "2027-01-31T09:30:15Z", "monthly", []string{
			"2027-02-28T09:30:15Z", "2027-03-31T09:30:15Z", "2027-04-30T09:30:15Z", "2027-05-31T09:30:15Z",
		}},
		{"leap February", "2028-01-31T23:59:59Z", "monthly", []string{"2028-02-29T23:59:59Z", "2028-03-31T23:59:59Z"}},
		{"over new year", "2027-11-30T00:00:00Z", "monthly", []string{"2027-12-30T00:00:00Z", "2028-01-30T00:00:00Z", "2028-02-29T00:00:00Z", "2028-03-30T00:00:00Z"}},
		{"29 February yearly", "2028-02-29T12:00:00Z", "yearly", []string{
			"2029-02-28T12:00:00Z", "2030-02-28T12:00:00Z", "2031-02-28T12:00:00Z", "2032-02-29T12:00:00Z",
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newPlanEnv(t, "u1")
			e.at(c.start)
			e.subscribe("u1", c.plan, cardOK)
			from := c.start
			for i, end := range c.ends {
				e.wantPlan("u1", c.plan, "active", from, end)
				e.at(end)
				e.clk.add(-time.Millisecond)
				if n := e.renew(); n != (payment.Renewals{}) {
					t.Fatal("early", n)
				}
				e.clk.add(time.Millisecond)
				if n := e.renew(); n.Renewed != 1 {
					t.Fatal(i, n)
				}
				from = end
			}
			if n := e.charges(); n != int64(len(c.ends))+1 {
				t.Fatal(n)
			}
		})
	}
}

func TestTestAccount_SixRenewalsThenCancelsItself(t *testing.T) {
	for _, c := range []struct {
		plan  string
		every time.Duration
	}{{"monthly", 3 * time.Minute}, {"yearly", 10 * time.Minute}} {
		t.Run(c.plan, func(t *testing.T) {
			e := newPlanEnv(t, "u1")
			e.test("u1", true)
			e.subscribe("u1", c.plan, cardOK)
			if s := e.plan("u1"); s["testMode"] != true {
				t.Fatal(s)
			}
			for i := 1; i <= payment.TestRenewalLimit; i++ {
				e.clk.add(c.every)
				if n := e.renew(); n.Renewed != 1 {
					t.Fatal(i, n)
				}
				if n := e.renew(); n != (payment.Renewals{}) { // the same pass again
					t.Fatal(i, n)
				}
				want := "active"
				if i == payment.TestRenewalLimit {
					want = "canceled"
				}
				if s := e.plan("u1"); s["status"] != want {
					t.Fatal(i, s)
				}
			}
			e.clk.add(c.every - time.Second)
			if p, _ := e.svc.CurrentPlan(t.Context(), "u1"); p != c.plan {
				t.Fatal("benefits until the end", p)
			}
			e.clk.add(time.Second)
			if s := e.plan("u1"); s["status"] != "expired" { // before the job
				t.Fatal(s)
			}
			if n := e.renew(); n.Expired != 1 {
				t.Fatal(n)
			}
			e.clk.add(24 * time.Hour)
			if n := e.renew(); n != (payment.Renewals{}) {
				t.Fatal(n)
			}
			if p, _ := e.svc.CurrentPlan(t.Context(), "u1"); p != "" {
				t.Fatal(p)
			}
			if n := e.charges(); n != 7 {
				t.Fatal("charges", n)
			}
			if n := e.count("SELECT COUNT(DISTINCT order_ref) FROM payment_transactions"); n != 7 {
				t.Fatal("orders", n)
			}
			for name, want := range map[string]int64{"subscription_started": 1, "subscription_renewed": 6, "subscription_expired": 1, "payment_succeeded": 7} {
				if n := e.events(name); n != want {
					t.Fatal(name, n)
				}
			}
		})
	}
}

func TestTestAccount_ResumingAfterTheLimitGivesSixMore(t *testing.T) {
	e := newPlanEnv(t, "u1")
	e.test("u1", true)
	e.subscribe("u1", "monthly", cardOK)
	for range payment.TestRenewalLimit {
		e.clk.add(3 * time.Minute)
		e.renew()
	}
	if _, err := e.svc.ResumeSubscription(t.Context(), "u1"); err != nil {
		t.Fatal(err)
	}
	e.clk.add(3 * time.Minute)
	if n := e.renew(); n.Renewed != 1 || e.plan("u1")["status"] != "active" {
		t.Fatal(n, e.plan("u1"))
	}
}

func TestTestAccount_MarkingAndUnmarkingFollowFromTheNextPeriod(t *testing.T) {
	e := newPlanEnv(t, "u1")
	e.subscribe("u1", "monthly", cardOK)
	e.test("u1", true)
	s := e.wantPlan("u1", "monthly", "active", "2027-01-20T08:00:00Z", "2027-02-20T08:00:00Z")
	if s["testMode"] != false {
		t.Fatal(s)
	}
	e.clk.add(time.Hour)
	if n := e.renew(); n != (payment.Renewals{}) {
		t.Fatal(n)
	}
	e.at("2027-02-20T08:00:00Z")
	e.renew()
	s = e.wantPlan("u1", "monthly", "active", "2027-02-20T08:00:00Z", "2027-02-20T08:03:00Z")
	if s["testMode"] != true {
		t.Fatal(s)
	}
	e.test("u1", false)
	e.at("2027-02-20T08:03:00Z")
	e.renew()
	s = e.wantPlan("u1", "monthly", "active", "2027-02-20T08:03:00Z", "2027-03-20T08:03:00Z")
	if s["testMode"] != false || e.charges() != 3 {
		t.Fatal(s)
	}
}

func TestRenewal_ParallelPassesAndARestartChargeOnce(t *testing.T) {
	e := newPlanEnv(t, "u1", "u2", "u3")
	for _, u := range []string{"u1", "u2", "u3"} {
		e.subscribe(u, "monthly", cardOK)
	}
	e.at("2027-02-20T08:00:00Z")
	var wg sync.WaitGroup
	var mu sync.Mutex
	renewed := 0
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := e.svc.RenewSubscriptions(context.Background())
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			defer mu.Unlock()
			renewed += n.Renewed
		}()
	}
	wg.Wait()
	if renewed != 3 || e.charges() != 6 {
		t.Fatal(renewed, e.charges())
	}
	e.clk.add(time.Hour)
	e.start() // the server restarts in the middle of a period
	if n := e.renew(); n != (payment.Renewals{}) || e.charges() != 6 {
		t.Fatal(n)
	}
}

// A write that fails after the card was charged undoes the charge, and the
// broken plan does not stop the other one.
func TestRenewal_AFailedWriteTakesNoMoneyAndDoesNotStopTheOthers(t *testing.T) {
	e := newPlanEnv(t, "u1", "u2")
	e.subscribe("u1", "monthly", cardOK)
	e.subscribe("u2", "monthly", cardOK)
	before := e.cardIsSum()
	if _, err := e.db.Write.ExecContext(t.Context(), `CREATE TRIGGER broken BEFORE INSERT ON subscription_periods
		WHEN NEW.user_id = 'u1' BEGIN SELECT RAISE(ABORT, 'broken'); END`); err != nil {
		t.Fatal(err)
	}
	e.at("2027-02-20T08:00:00Z")
	n, err := e.svc.RenewSubscriptions(t.Context())
	if err == nil || n.Renewed != 1 {
		t.Fatal(n, err)
	}
	if e.cardIsSum() != before-99_000 || e.charges() != 3 {
		t.Fatal("u1 was charged", e.cardIsSum(), before)
	}
	e.wantPlan("u1", "monthly", "active", "2027-01-20T08:00:00Z", "2027-02-20T08:00:00Z")
	// Postponed: the next pass leaves it, a minute later it is tried again.
	if n := e.renew(); n != (payment.Renewals{}) {
		t.Fatal(n)
	}
	if _, err := e.db.Write.ExecContext(t.Context(), "DROP TRIGGER broken"); err != nil {
		t.Fatal(err)
	}
	e.clk.add(time.Minute)
	if n := e.renew(); n.Renewed != 1 || e.charges() != 4 {
		t.Fatal(n)
	}
	e.wantPlan("u1", "monthly", "active", "2027-02-20T08:00:00Z", "2027-03-20T08:00:00Z")
}

func TestPurchase_AFailedWriteTakesNoMoney(t *testing.T) {
	e := newPlanEnv(t, "u1")
	if _, err := e.db.Write.ExecContext(t.Context(), `CREATE TRIGGER broken BEFORE INSERT ON events
		WHEN NEW.name = 'subscription_started' BEGIN SELECT RAISE(ABORT, 'broken'); END`); err != nil {
		t.Fatal(err)
	}
	id, page := e.buy("u1", reqA, "monthly")
	w := e.post(page, cardOK.fill(e.form(page)))
	if w.Code != 500 || e.charges() != 0 || e.status("u1", id)["status"] != "pending" || e.plan("u1") != nil {
		t.Fatal(w.Code, e.plan("u1"))
	}
}

func TestPastDue_NoMoneyThenOneRetryThenExpired(t *testing.T) {
	e := newPlanEnv(t, "u1")
	e.subscribe("u1", "monthly", cardMonth) // 150.000đ: one month
	e.at("2027-02-20T08:00:00Z")
	if n := e.renew(); n.PastDue != 1 {
		t.Fatal(n)
	}
	s := e.wantPlan("u1", "monthly", "past_due", "2027-01-20T08:00:00Z", "2027-02-20T08:00:00Z")
	if s["graceEndsAt"] != "2027-02-23T08:00:00Z" {
		t.Fatal(s)
	}
	if p, _ := e.svc.CurrentPlan(t.Context(), "u1"); p != "monthly" {
		t.Fatal("benefits in the grace", p)
	}
	e.clk.add(3*24*time.Hour - time.Second)
	if n := e.renew(); n != (payment.Renewals{}) {
		t.Fatal(n)
	}
	e.clk.add(time.Second)
	if n := e.renew(); n.Expired != 1 {
		t.Fatal(n)
	}
	s = e.plan("u1")
	if s["status"] != "expired" || s["graceEndsAt"] != nil || e.charges() != 1 {
		t.Fatal(s)
	}
	items, _ := e.history("u1", "")
	if len(items) != 3 {
		t.Fatal(items)
	}
	for _, i := range items[:2] {
		if i["kind"] != "subscription_renewal" || i["status"] != "failed" || i["failureCode"] != "insufficient_funds" ||
			i["periodStart"] != "2027-02-20T08:00:00Z" || i["periodEnd"] != "2027-03-20T08:00:00Z" {
			t.Fatal(i)
		}
	}
	if e.events("payment_failed") != 2 || e.events("subscription_expired") != 1 {
		t.Fatal("events")
	}
	e.clk.add(100 * 24 * time.Hour)
	if n := e.renew(); n != (payment.Renewals{}) {
		t.Fatal(n)
	}
}

func TestPastDue_TheCardThatRefusesRenewalsAndTheTestGrace(t *testing.T) {
	e := newPlanEnv(t, "u1")
	e.test("u1", true)
	e.subscribe("u1", "monthly", cardRenewal)
	e.clk.add(3 * time.Minute)
	e.renew()
	s := e.plan("u1")
	if s["status"] != "past_due" || s["graceEndsAt"] != "2027-01-20T08:04:00Z" {
		t.Fatal(s)
	}
	e.clk.add(time.Minute)
	if n := e.renew(); n.Expired != 1 {
		t.Fatal(n)
	}
}

func TestPastDue_ANewCardPaysTheOwedPeriod(t *testing.T) {
	for _, c := range []struct {
		name string
		pay  func(e *env, page string)
	}{
		{"plain", func(e *env, page string) { e.payWith(page, cardOK) }},
		{"after a decline", func(e *env, page string) { e.payWith(page, cardDeclined); e.payWith(page, cardOK) }},
		{"with a code", func(e *env, page string) { e.payWith(page, cardOTP); e.code(page, "246810") }},
		{"slow", func(e *env, page string) {
			e.payWith(page, cardSlow)
			e.clk.add(payment.SlowDelay)
			e.job()
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newPlanEnv(t, "u1")
			e.subscribe("u1", "monthly", cardRenewal)
			e.at("2027-02-20T08:00:00Z")
			e.renew()
			e.clk.add(24 * time.Hour)
			id, page := e.buy("u1", nextRequest(), "monthly")
			c.pay(e, page)
			if s := e.status("u1", id)["status"]; s != "succeeded" {
				t.Fatal(s)
			}
			// The period goes on from the anchor, not from the day it was paid.
			e.wantPlan("u1", "monthly", "active", "2027-02-20T08:00:00Z", "2027-03-20T08:00:00Z")
			if e.charges() != 2 || e.events("subscription_renewed") != 1 {
				t.Fatal(e.charges())
			}
			if n := e.count(`SELECT COUNT(*) FROM payment_transactions WHERE status = 'succeeded' AND kind = 'subscription_renewal'
				AND order_ref LIKE 'subscription:%:2'`); n != 1 {
				t.Fatal("renewal line", n)
			}
			e.clk.add(5 * 24 * time.Hour) // past the old grace
			if n := e.renew(); n != (payment.Renewals{}) {
				t.Fatal(n)
			}
		})
	}
}

// A payment opened while past_due, paid after the retry of the job got the
// money: nothing is charged twice.
func TestPastDue_TheRetryWinsOverAnOpenPayment(t *testing.T) {
	e := newPlanEnv(t, "u1")
	e.subscribe("u1", "monthly", cardMonth)
	e.at("2027-02-20T08:00:00Z")
	e.renew()
	e.at("2027-02-23T07:59:00Z")
	id, page := e.buy("u1", nextRequest(), "monthly")
	form := cardOK.fill(e.form(page))
	if _, err := payment.NewVirtualGateway(e.db, e.clk, discard()).TopUp(t.Context(), 8, 100_000, "00000000000000000000000000000001", "admin", "r"); err != nil {
		t.Fatal(err)
	}
	e.at("2027-02-23T08:00:00Z")
	if n := e.renew(); n.Renewed != 1 {
		t.Fatal(n)
	}
	e.post(page, form)
	if s := e.status("u1", id)["status"]; s != "canceled" || e.charges() != 2 {
		t.Fatal(s, e.charges())
	}
	_, body := e.get(page, "vi")
	has(t, body, "Bạn đã có gói này. Không trừ tiền.")
}

func TestPurchase_ThePlanOneHasIsRefused(t *testing.T) {
	e := newPlanEnv(t, "u1", "u2")
	e.subscribe("u1", "monthly", cardOK)
	body := func(plan string) string { return `{"requestId":"` + nextRequest() + `","productId":"` + plan + `"}` }
	e.wantError("u1", "POST", "/v1/payments/orders", body("monthly"), 409, "subscription_exists")
	e.subscribe("u2", "yearly", cardOK)
	e.wantError("u2", "POST", "/v1/payments/orders", body("monthly"), 409, "subscription_exists")
	e.wantError("u2", "POST", "/v1/payments/orders", body("yearly"), 409, "subscription_exists")
	if _, err := e.svc.CancelSubscription(t.Context(), "u1"); err != nil {
		t.Fatal(err)
	}
	e.wantError("u1", "POST", "/v1/payments/orders", body("monthly"), 409, "subscription_exists")
	e.at("2027-02-20T08:00:00Z") // over, the job has not looked yet
	e.subscribe("u1", "monthly", cardOK)
	e.wantPlan("u1", "monthly", "active", "2027-02-20T08:00:00Z", "2027-03-20T08:00:00Z")
}

func TestPurchase_TwoPaymentsAtOnceBuyOnePlan(t *testing.T) {
	e := newPlanEnv(t, "u1")
	idA, pageA := e.buy("u1", reqA, "monthly")
	// A user has one open payment; two are forced here, the charge must hold by itself.
	e.set("UPDATE payments SET status = 'expired' WHERE id = ?", idA)
	idB, pageB := e.buy("u1", reqB, "monthly")
	e.set("UPDATE payments SET status = 'pending' WHERE id = ?", idA)
	forms := []struct {
		page string
		id   string
	}{{pageA, idA}, {pageB, idB}}
	a, b := cardOK.fill(e.form(pageA)), cardOK.fill(e.form(pageB))
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				e.post(forms[0].page, a)
			} else {
				e.post(forms[1].page, b)
			}
		}()
	}
	wg.Wait()
	got := []any{e.status("u1", idA)["status"], e.status("u1", idB)["status"]}
	if fmt.Sprint(got) != "[succeeded canceled]" && fmt.Sprint(got) != "[canceled succeeded]" {
		t.Fatal(got)
	}
	if e.charges() != 1 || e.events("subscription_started") != 1 || e.count("SELECT COUNT(*) FROM subscription_periods") != 1 {
		t.Fatal("bought twice")
	}
}

func TestPlanChange_MonthToYearAtOnceAndYearToMonthAtTheEnd(t *testing.T) {
	e := newPlanEnv(t, "u1")
	e.subscribe("u1", "monthly", cardOK)
	e.wantError("u1", "POST", "/v1/payments/subscription/plan-change", `{"planId":"yearly"}`, 409, "payment_required")
	e.clk.add(24 * time.Hour)
	e.subscribe("u1", "yearly", cardOK)
	e.wantPlan("u1", "yearly", "active", "2027-01-21T08:00:00Z", "2028-01-21T08:00:00Z")
	if w, out := e.api("u1", "POST", "/v1/payments/subscription/plan-change", `{"planId":"monthly"}`); w.Code != 200 ||
		out["subscription"].(map[string]any)["nextPlanId"] != "monthly" {
		t.Fatal(w.Code, w.Body.String())
	}
	if w, out := e.api("u1", "POST", "/v1/payments/subscription/plan-change", `{"planId":"yearly"}`); w.Code != 200 ||
		out["subscription"].(map[string]any)["nextPlanId"] != nil {
		t.Fatal(w.Code, w.Body.String())
	}
	e.api("u1", "POST", "/v1/payments/subscription/plan-change", `{"planId":"monthly"}`)
	e.at("2027-02-20T08:00:00Z") // the old month is nothing any more
	if n := e.renew(); n != (payment.Renewals{}) {
		t.Fatal(n)
	}
	e.at("2028-01-21T08:00:00Z")
	if n := e.renew(); n.Renewed != 1 {
		t.Fatal(n)
	}
	s := e.wantPlan("u1", "monthly", "active", "2028-01-21T08:00:00Z", "2028-02-21T08:00:00Z")
	if s["nextPlanId"] != nil || e.text("SELECT amount_vnd FROM payment_transactions ORDER BY seq DESC LIMIT 1") != "99000" {
		t.Fatal(s)
	}
	e.wantError("u1", "POST", "/v1/payments/subscription/plan-change", `{"planId":"weekly"}`, 400, "invalid_parameter")
	e.wantError("u1", "POST", "/v1/payments/subscription/plan-change", `{}`, 400, "invalid_body")
}

func TestCancelAndResume(t *testing.T) {
	e := newPlanEnv(t, "u1")
	for _, path := range []string{"cancel", "resume"} {
		e.wantError("u1", "POST", "/v1/payments/subscription/"+path, "", 409, "no_active_subscription")
	}
	e.wantError("u1", "POST", "/v1/payments/subscription/plan-change", `{"planId":"monthly"}`, 409, "no_active_subscription")
	e.subscribe("u1", "monthly", cardOK)
	// Selling off changes nothing for who bought (api.md §13.4).
	delete(e.flags, flags.Subscription)
	e.wantError("u1", "POST", "/v1/payments/subscription/plan-change", `{"planId":"monthly"}`, 403, "feature_disabled")
	for _, c := range []struct{ path, want string }{{"cancel", "canceled"}, {"cancel", "canceled"}, {"resume", "active"}, {"resume", "active"}, {"cancel", "canceled"}} {
		w, out := e.api("u1", "POST", "/v1/payments/subscription/"+c.path, "")
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || out["subscription"].(map[string]any)["status"] != c.want {
			t.Fatal(c, w.Code, w.Body.String())
		}
	}
	e.at("2027-02-20T08:00:00Z")
	e.wantError("u1", "POST", "/v1/payments/subscription/resume", "", 409, "no_active_subscription")
	if n := e.renew(); n.Expired != 1 || e.charges() != 1 {
		t.Fatal(n)
	}
	for _, path := range []string{"", "/cancel", "/resume", "/plan-change"} {
		method := "POST"
		if path == "" {
			method = "GET"
		}
		e.wantError("", method, "/v1/payments/subscription"+path, "", 401, "unauthorized")
	}
}

func TestCancel_WhilePastDueEndsAtOnce(t *testing.T) {
	e := newPlanEnv(t, "u1")
	e.subscribe("u1", "monthly", cardRenewal)
	e.at("2027-02-20T08:00:00Z")
	e.renew()
	cur, err := e.svc.CancelSubscription(t.Context(), "u1")
	if err != nil || cur.Subscription.Status != "expired" || cur.Entitlements != (payment.Entitlements{}) {
		t.Fatal(cur, err)
	}
	e.clk.add(3 * 24 * time.Hour)
	if n := e.renew(); n != (payment.Renewals{}) || e.events("subscription_expired") != 1 {
		t.Fatal(n)
	}
}

func TestCancel_RacingWithTheRenewal(t *testing.T) {
	for range 10 {
		e := newPlanEnv(t, "u1")
		e.subscribe("u1", "monthly", cardOK)
		e.at("2027-02-20T08:00:00Z")
		var wg sync.WaitGroup
		var cancelErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, cancelErr = e.svc.CancelSubscription(context.Background(), "u1")
		}()
		go func() {
			defer wg.Done()
			if _, err := e.svc.RenewSubscriptions(context.Background()); err != nil {
				t.Error(err)
			}
		}()
		wg.Wait()
		e.renew()
		if cancelErr != nil {
			t.Fatal(cancelErr)
		}
		// Either the renewal came first and the new month is canceled, or the
		// cancel did and nothing more is charged.
		status, n := e.plan("u1")["status"], e.charges()
		if got := fmt.Sprint(n, status); got != "2canceled" && got != "1expired" {
			t.Fatal(n, status)
		}
	}
}

func TestDowntime_OnePeriodAndNothingIsChargedBackwards(t *testing.T) {
	e := newPlanEnv(t, "active", "canceled", "owing")
	e.subscribe("active", "monthly", cardOK)
	e.subscribe("canceled", "monthly", cardOK)
	e.subscribe("owing", "monthly", cardRenewal)
	if _, err := e.svc.CancelSubscription(t.Context(), "canceled"); err != nil {
		t.Fatal(err)
	}
	e.at("2027-05-25T10:00:00Z") // the server was off for three months
	if n := e.renew(); n != (payment.Renewals{Renewed: 1, PastDue: 1, Expired: 1}) {
		t.Fatal(n)
	}
	if n := e.renew(); n != (payment.Renewals{}) {
		t.Fatal(n)
	}
	e.wantPlan("active", "monthly", "active", "2027-05-25T10:00:00Z", "2027-06-25T10:00:00Z")
	if e.charges() != 4 || e.plan("canceled")["status"] != "expired" {
		t.Fatal(e.charges())
	}
	// The next month is counted from the new anchor.
	e.at("2027-06-25T10:00:00Z")
	e.renew()
	e.wantPlan("active", "monthly", "active", "2027-06-25T10:00:00Z", "2027-07-25T10:00:00Z")
}

func TestDowntime_ALongOverdueRetryStartsNow(t *testing.T) {
	e := newPlanEnv(t, "u1")
	e.subscribe("u1", "monthly", cardMonth)
	e.at("2027-02-20T08:00:00Z")
	e.renew()
	if _, err := payment.NewVirtualGateway(e.db, e.clk, discard()).TopUp(t.Context(), 8, 100_000, "00000000000000000000000000000002", "admin", "r"); err != nil {
		t.Fatal(err)
	}
	e.at("2027-05-25T10:00:00Z")
	if n := e.renew(); n.Renewed != 1 || e.charges() != 2 {
		t.Fatal(n)
	}
	e.wantPlan("u1", "monthly", "active", "2027-05-25T10:00:00Z", "2027-06-25T10:00:00Z")
}

func TestClock_JumpingBackAndForthChargesNothingTwice(t *testing.T) {
	e := newPlanEnv(t, "u1")
	e.subscribe("u1", "monthly", cardOK)
	e.at("2027-02-20T08:00:00Z")
	e.renew()
	for _, when := range []string{"2027-01-01T00:00:00Z", "2027-02-20T08:00:00Z", "2027-03-19T00:00:00Z"} {
		e.at(when)
		if n := e.renew(); n != (payment.Renewals{}) {
			t.Fatal(when, n)
		}
	}
	if e.charges() != 2 {
		t.Fatal(e.charges())
	}
}

func TestRefund_OfTheRunningPeriodEndsThePlan(t *testing.T) {
	e := newPlanEnv(t, "u1")
	e.subscribe("u1", "monthly", cardOK)
	e.at("2027-02-20T08:00:00Z")
	e.renew()
	first := e.text("SELECT id FROM payment_transactions WHERE kind = 'subscription_purchase'")
	second := e.text("SELECT id FROM payment_transactions WHERE kind = 'subscription_renewal'")
	d, err := e.svc.Transaction(t.Context(), first)
	if err != nil || d.EndsPlan {
		t.Fatal(d, err)
	}
	// An old period: the money goes back, the plan stays.
	if _, err := e.svc.Refund(t.Context(), first, "admin", "r"); err != nil {
		t.Fatal(err)
	}
	e.wantPlan("u1", "monthly", "active", "2027-02-20T08:00:00Z", "2027-03-20T08:00:00Z")
	if d, err = e.svc.Transaction(t.Context(), second); err != nil || !d.EndsPlan {
		t.Fatal(d, err)
	}
	events := e.count("SELECT COUNT(*) FROM events")
	out, err := e.svc.Refund(t.Context(), second, "admin", "r")
	if err != nil || out.Line.AmountVND != -99_000 || out.Line.PeriodEnd == 0 {
		t.Fatal(out, err)
	}
	if s := e.plan("u1"); s["status"] != "expired" || e.count("SELECT COUNT(*) FROM events") != events {
		t.Fatal(s)
	}
	if p, _ := e.svc.CurrentPlan(t.Context(), "u1"); p != "" || e.cardIsSum() != cardFull {
		t.Fatal(p, e.cardIsSum())
	}
	e.at("2027-03-20T08:00:00Z")
	if n := e.renew(); n != (payment.Renewals{}) {
		t.Fatal(n)
	}
	if again, err := e.svc.Refund(t.Context(), second, "admin", "r"); err != nil || !again.Duplicate {
		t.Fatal(again, err)
	}
	// Buying again starts over.
	e.subscribe("u1", "monthly", cardOK)
	e.wantPlan("u1", "monthly", "active", "2027-03-20T08:00:00Z", "2027-04-20T08:00:00Z")
}

func TestDeletedAccount_TheJobLeavesItAndTheLinesStay(t *testing.T) {
	e := newPlanEnv(t, "u1", "u2")
	e.test("u1", true)
	e.subscribe("u1", "monthly", cardOK)
	id, page := e.buy("u2", reqA, "monthly")
	form := cardOK.fill(e.form(page))
	for _, u := range []string{"u1", "u2"} {
		if _, err := e.db.DeleteUser(t.Context(), u); err != nil {
			t.Fatal(err)
		}
	}
	e.clk.add(time.Hour)
	if n := e.renew(); n != (payment.Renewals{}) {
		t.Fatal(n)
	}
	e.post(page, form) // the payment is gone with its account
	for _, table := range []string{"subscriptions", "subscription_periods", "test_accounts", "payments"} {
		if n := e.count("SELECT COUNT(*) FROM " + table); n != 0 {
			t.Fatal(table, n, id)
		}
	}
	if e.charges() != 1 {
		t.Fatal(e.charges())
	}
	e.wantError("u1", "POST", "/v1/payments/subscription/cancel", "", 409, "no_active_subscription")
}

func TestSubscription_Contract(t *testing.T) {
	e := newPlanEnv(t, "u1")
	w, _ := e.api("u1", "GET", "/v1/payments/subscription", "")
	if got := strings.TrimSpace(w.Body.String()); got != `{"subscription":null,"entitlements":{"rewardDiscountPercent":0,"quizRetries":0}}` ||
		w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(got)
	}
	e.subscribe("u1", "monthly", cardOK)
	w, _ = e.api("u1", "GET", "/v1/payments/subscription", "")
	want := `{"subscription":{"planId":"monthly","status":"active","currentPeriodStart":"2027-01-20T08:00:00Z",` +
		`"currentPeriodEnd":"2027-02-20T08:00:00Z","graceEndsAt":null,"nextPlanId":null,"cardLast4":"0103","testMode":false},` +
		`"entitlements":{"rewardDiscountPercent":5,"quizRetries":1}}`
	if got := strings.TrimSpace(w.Body.String()); got != want {
		t.Fatal(got)
	}
	items, _ := e.history("u1", "")
	if i := items[0]; i["kind"] != "subscription_purchase" || i["productId"] != "monthly" || i["amountVnd"] != 99000.0 || i["credits"] != nil ||
		i["periodStart"] != "2027-01-20T08:00:00Z" || i["periodEnd"] != "2027-02-20T08:00:00Z" {
		t.Fatal(i)
	}
	if y := payment.PlanEntitlements("yearly"); y != (payment.Entitlements{RewardDiscountPercent: 10, QuizRetries: 2}) {
		t.Fatal(y)
	}
}

func TestPage_APlan(t *testing.T) {
	e := newPlanEnv(t, "u1")
	id, page := e.buy("u1", reqA, "yearly")
	_, en := e.get(page, "en")
	has(t, en, "Yearly plan", "990.000đ")
	_, vi := e.get(page, "vi")
	has(t, vi, "Gói năm")
	body := e.payWith(page, cardOK)
	has(t, body, "Your plan is now active.", "Yearly plan")
	_, vi = e.get(page, "vi")
	has(t, vi, "Gói của bạn đã được bật.")
	for _, b := range []string{en, vi, body} {
		if strings.Contains(b, "credit") {
			t.Fatal("credit on a plan page", b)
		}
	}
	if p := e.status("u1", id); p["creditBalance"] != nil || p["status"] != "succeeded" {
		t.Fatal(p)
	}
}

func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }
