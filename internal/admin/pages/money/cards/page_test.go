package cards_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestCards_ListShowsWhatIsNeededToPay(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	body := e.Get(t, c, "/admin/money/cards")
	server.MustContain(t, body, `href="/admin/money/cards" class="active"`, "no real card", "9999 0000 0000 0103", "TEST SUCCESS", "12/40", "123",
		"246810", "100.000.000đ", "150.000đ", "01/20", "Card expired", `href="/admin/money/cards?id=8"`)
	for _, p := range []string{"/admin/money/cards?id=99", "/admin/money/cards?id=x"} {
		if rec := e.Do(http.MethodGet, p, nil, server.Cookie(c)); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d", p, rec.Code)
		}
	}
	if rec := e.Do(http.MethodGet, "/admin/money/cards", nil); rec.Code != http.StatusSeeOther {
		t.Error("without a session:", rec.Code)
	}
}

func TestCards_DetailShowsHistoryWithDeclinesAndPages(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	seed.Charge(t, e, 8, "payment:a")
	seed.Charge(t, e, 8, "payment:b")
	body := e.Get(t, c, "/admin/money/cards?id=8")
	server.MustContain(t, body, "Initial balance", "+150.000đ", "Payment monthly", "a***@example.com", "-99.000đ", "51.000đ",
		"insufficient_funds", "(asked 99.000đ)")
	if strings.Contains(body, "ash.ketchum") || strings.Contains(body, "Older lines") || strings.Contains(body, "Newest lines") {
		t.Error("whole email, or paging links on a single page")
	}
	for i := range admin.PageSize {
		seed.Charge(t, e, 8, fmt.Sprint("payment:more", i))
	}
	body = e.Get(t, c, "/admin/money/cards?id=8")
	server.MustContain(t, body, "Older lines", "/admin/money/cards?id=8&amp;before=")
	_, rest, _ := strings.Cut(body, "/admin/money/cards?id=8&amp;before=")
	before, _, _ := strings.Cut(rest, `"`)
	older := e.Get(t, c, "/admin/money/cards?id=8&before="+before)
	server.MustContain(t, older, "Initial balance", "Newest lines")
}

func TestCards_TopUpAndResetAreTwoStepsAndSavedOnce(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	form := []string{"id", "8", "operation", "topup", "amount", "50000"}
	code, body, _ := e.CreditPost(c, token, "/admin/money/cards", form...)
	if code != http.StatusOK {
		t.Fatalf("review: %d %s", code, body)
	}
	server.MustContain(t, body, "Top up card ending 0806 with 50.000đ", "150.000đ", "<strong>200.000đ</strong>", `action="/admin/money/cards/apply"`)
	if e.CardBalance(t, 8) != 150_000 {
		t.Fatal("review saved")
	}
	apply := append(form, "nonce", server.NonceField.FindStringSubmatch(body)[1])

	// Submitted twice at once.
	locs := make([]string, 2)
	var wg sync.WaitGroup
	for i := range locs {
		wg.Go(func() { _, _, locs[i] = e.CreditPost(c, token, "/admin/money/cards/apply", apply...) })
	}
	wg.Wait()
	got := strings.Join(locs, " ")
	if !strings.Contains(got, "done=saved&id=8") || !strings.Contains(got, "done=duplicate&id=8") {
		t.Error(got)
	}
	if b := e.CardBalance(t, 8); b != 200_000 {
		t.Fatal("balance", b)
	}
	// Again after a restart, which forgets the runs in RAM (and the sessions).
	e.Restart(t)
	c = e.Login(t)
	token = e.CSRF(t, c)
	_, _, loc := e.CreditPost(c, token, "/admin/money/cards/apply", apply...)
	if loc != "/admin/money/cards?done=duplicate&id=8" || e.CardBalance(t, 8) != 200_000 {
		t.Error(loc)
	}
	server.MustContain(t, e.Get(t, c, loc), "nothing was changed a second time", "Top up by admin", "+50.000đ")

	seed.Charge(t, e, 8, "payment:a")
	_, body, _ = e.CreditPost(c, token, "/admin/money/cards", "id", "8", "operation", "reset")
	server.MustContain(t, body, "Set card ending 0806 back to 150.000đ", "101.000đ", "<strong>150.000đ</strong>")
	reset := []string{"id", "8", "operation", "reset", "nonce", server.NonceField.FindStringSubmatch(body)[1]}
	for _, done := range []string{"saved", "duplicate"} {
		if code, _, loc := e.CreditPost(c, token, "/admin/money/cards/apply", reset...); code != http.StatusSeeOther || loc != "/admin/money/cards?done="+done+"&id=8" {
			t.Fatal(code, loc)
		}
	}
	server.MustContain(t, e.Get(t, c, "/admin/money/cards?id=8"), "Balance set back by admin", "+49.000đ", "Payment monthly", "-99.000đ")
	if e.CardBalance(t, 8) != 150_000 {
		t.Error("balance", e.CardBalance(t, 8))
	}
	_, body, _ = e.CreditPost(c, token, "/admin/money/cards", "id", "8", "operation", "reset")
	server.MustContain(t, body, "Nothing to change")

	logs := e.Stdout.String()
	if !strings.Contains(logs, "virtual card balance changed") || strings.Contains(logs, "9999000000000806") {
		t.Error("expected a log line without the card number")
	}
}

func TestCards_BadFormsWriteNothing(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	token := e.CSRF(t, c)
	nonce := strings.Repeat("a", 32)
	for _, path := range []string{"/admin/money/cards", "/admin/money/cards/apply"} {
		for name, tc := range map[string]struct {
			id, op, amount string
			code           int
		}{
			"zero":       {"1", "topup", "0", http.StatusBadRequest},
			"negative":   {"1", "topup", "-5", http.StatusBadRequest},
			"fraction":   {"1", "topup", "1.5", http.StatusBadRequest},
			"too big":    {"1", "topup", "100000001", http.StatusBadRequest},
			"bad action": {"1", "set", "5", http.StatusBadRequest},
			"no card":    {"99", "topup", "5", http.StatusNotFound},
		} {
			if code, _, _ := e.CreditPost(c, token, path, "id", tc.id, "operation", tc.op, "amount", tc.amount, "nonce", nonce); code != tc.code {
				t.Errorf("%s %s: %d", path, name, code)
			}
		}
		if code, _, _ := e.CreditPost(c, "wrong", path, "id", "1", "operation", "topup", "amount", "5", "nonce", nonce); code != http.StatusForbidden {
			t.Errorf("%s without CSRF: %d", path, code)
		}
	}
	if code, _, _ := e.CreditPost(c, token, "/admin/money/cards/apply", "id", "1", "operation", "topup", "amount", "5", "nonce", "x"); code != http.StatusBadRequest {
		t.Error("bad nonce:", code)
	}
	if e.CardBalance(t, 1) != 100_000_000 {
		t.Error("balance changed")
	}
}
