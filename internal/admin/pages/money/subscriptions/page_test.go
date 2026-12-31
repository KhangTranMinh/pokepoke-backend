package subscriptions_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestSubscriptions_ListDetailFiltersAndEmail(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	server.MustContain(t, e.Get(t, c, "/admin/subscriptions"), `href="/admin/subscriptions" class="active"`, "No subscriptions.", "No test accounts.", "No real money")
	// An account without a plan can be opened and marked.
	server.MustContain(t, e.Get(t, c, "/admin/subscriptions?user="+seed.FlagUser), "never had a plan", "No paid periods.", "Review: mark as test account")
	seed.Plan(t, e)

	body := e.Get(t, c, "/admin/subscriptions")
	server.MustContain(t, body, "a***@example.com", "monthly", ">active<", "0103", "user="+seed.FlagUser)
	if strings.Contains(body, "ash.ketchum") {
		t.Error("whole email")
	}
	server.MustContain(t, e.Get(t, c, "/admin/subscriptions?status=active&plan=monthly"), "status=active&amp;user="+seed.FlagUser)
	for _, q := range []string{"?status=expired", "?plan=yearly", "?test=1", "?page=2"} {
		server.MustContain(t, e.Get(t, c, "/admin/subscriptions"+q), "No subscriptions.")
	}
	body = e.Get(t, c, "/admin/subscriptions?status=active&page=3&user="+seed.FlagUser)
	server.MustContain(t, body, `href="/admin/subscriptions?page=3&amp;status=active"`, "Paid periods", "payment:", "ending 0103", "/admin/transactions?user="+seed.FlagUser)

	code, _, loc := e.CreditPost(c, token, "/admin/subscriptions/find", "email", "ash.ketchum@example.com", "plan", "monthly")
	if code != http.StatusSeeOther || loc != "/admin/subscriptions?plan=monthly&user="+seed.FlagUser {
		t.Fatal(code, loc)
	}
	code, body, _ = e.CreditPost(c, token, "/admin/subscriptions/find", "email", "nobody@example.com")
	if code != http.StatusNotFound {
		t.Fatal(code)
	}
	server.MustContain(t, body, "No account has exactly this email.")
	for _, p := range []string{"/admin/subscriptions/find", "/admin/subscriptions", "/admin/subscriptions/apply"} {
		if code, _, _ := e.CreditPost(c, "wrong", p, "user", seed.FlagUser, "value", "on"); code != http.StatusForbidden {
			t.Error("without CSRF:", p, code)
		}
	}
	if rec := e.Do(http.MethodGet, "/admin/subscriptions?user=nobody", nil, server.Cookie(c)); rec.Code != http.StatusNotFound {
		t.Error(rec.Code)
	}
	if rec := e.Do(http.MethodGet, "/admin/subscriptions", nil); rec.Code != http.StatusSeeOther {
		t.Error("without a session:", rec.Code)
	}
	if strings.Contains(e.Stdout.String(), "ash.ketchum") {
		t.Error("email in the log")
	}
}

func TestSubscriptions_TestSwitchTakesTwoStepsAndHappensOnce(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	marked := func() bool {
		on, err := e.DB.TestAccount(t.Context(), seed.FlagUser)
		if err != nil {
			t.Fatal(err)
		}
		return on
	}
	form := []string{"user", seed.FlagUser, "value", "on", "status", "active"}
	code, body, _ := e.CreditPost(c, token, "/admin/subscriptions", form...)
	if code != http.StatusOK || marked() {
		t.Fatal("review wrote", code, body)
	}
	server.MustContain(t, body, "as a test account", `action="/admin/subscriptions/apply"`)
	if code, _, _ := e.CreditPost(c, token, "/admin/subscriptions/apply", form...); code != http.StatusBadRequest || marked() {
		t.Fatal("without nonce", code)
	}
	apply := append(form, "nonce", server.NonceField.FindStringSubmatch(body)[1])
	locs := make([]string, 2)
	var wg sync.WaitGroup
	for i := range locs {
		wg.Go(func() { _, _, locs[i] = e.CreditPost(c, token, "/admin/subscriptions/apply", apply...) })
	}
	wg.Wait()
	got := strings.Join(locs, " ")
	if !marked() || !strings.Contains(got, "done=saved&status=active&user="+seed.FlagUser) || !strings.Contains(got, "done=duplicate") {
		t.Fatal(got)
	}
	server.MustContain(t, e.Get(t, c, "/admin/subscriptions?user="+seed.FlagUser), "Review: make a normal account", "A test account:")
	server.MustContain(t, e.Get(t, c, "/admin/subscriptions"), "a***@example.com", ">admin<")
	_, body, _ = e.CreditPost(c, token, "/admin/subscriptions", form...)
	server.MustContain(t, body, "already was so")

	_, body, _ = e.CreditPost(c, token, "/admin/subscriptions", "user", seed.FlagUser, "value", "off")
	_, _, loc := e.CreditPost(c, token, "/admin/subscriptions/apply", "user", seed.FlagUser, "value", "off",
		"nonce", server.NonceField.FindStringSubmatch(body)[1])
	if marked() || !strings.Contains(loc, "done=saved") {
		t.Fatal(loc)
	}
	if code, _, _ := e.CreditPost(c, token, "/admin/subscriptions", "user", seed.FlagUser, "value", "maybe"); code != http.StatusBadRequest {
		t.Error(code)
	}
	if !strings.Contains(e.Stdout.String(), "test account changed") {
		t.Error("not logged")
	}
}
