package admin

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/payment"
)

func (e *env) pay(t *testing.T, card int64, order string) {
	t.Helper()
	gw := payment.NewFake(e.db, e.clk, e.dash.cfg.Log)
	err := e.db.InTx(context.Background(), func(tx *sql.Tx) error {
		_, err := gw.Charge(t.Context(), tx, payment.Charge{CardID: card, Amount: 99_000, Order: order, Key: order, UserID: flagUser, Product: "monthly"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) cardBalance(t *testing.T, id int64) int64 {
	t.Helper()
	c, ok, err := e.db.VirtualCard(t.Context(), id)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	return c.Balance
}

func TestCards_ListShowsWhatIsNeededToPay(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	body := e.get(t, c, "/admin/cards")
	mustContain(t, body, `href="/admin/cards" class="active"`, "no real card", "9999 0000 0000 0103", "TEST SUCCESS", "12/40", "123",
		"246810", "100.000.000đ", "150.000đ", "01/20", "Card expired", `href="/admin/cards?id=8"`)
	for _, p := range []string{"/admin/cards?id=99", "/admin/cards?id=x"} {
		if rec := e.do(http.MethodGet, p, nil, cookie(c)); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d", p, rec.Code)
		}
	}
	if rec := e.do(http.MethodGet, "/admin/cards", nil); rec.Code != http.StatusSeeOther {
		t.Error("without a session:", rec.Code)
	}
}

func TestCards_DetailShowsHistoryWithDeclinesAndPages(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	e.pay(t, 8, "payment:a")
	e.pay(t, 8, "payment:b")
	body := e.get(t, c, "/admin/cards?id=8")
	mustContain(t, body, "Initial balance", "+150.000đ", "Payment monthly", "a***@example.com", "-99.000đ", "51.000đ",
		"insufficient_funds", "(asked 99.000đ)")
	if strings.Contains(body, "ash.ketchum") || strings.Contains(body, "Older lines") || strings.Contains(body, "Newest lines") {
		t.Error("whole email, or paging links on a single page")
	}
	for i := range PageSize {
		e.pay(t, 8, fmt.Sprint("payment:more", i))
	}
	body = e.get(t, c, "/admin/cards?id=8")
	mustContain(t, body, "Older lines", "/admin/cards?id=8&amp;before=")
	_, rest, _ := strings.Cut(body, "/admin/cards?id=8&amp;before=")
	before, _, _ := strings.Cut(rest, `"`)
	older := e.get(t, c, "/admin/cards?id=8&before="+before)
	mustContain(t, older, "Initial balance", "Newest lines")
}

func TestCards_TopUpAndResetAreTwoStepsAndSavedOnce(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	token := e.csrf(t, c)
	form := []string{"id", "8", "operation", "topup", "amount", "50000"}
	code, body, _ := e.creditPost(c, token, "/admin/cards", form...)
	if code != http.StatusOK {
		t.Fatalf("review: %d %s", code, body)
	}
	mustContain(t, body, "Top up card ending 0806 with 50.000đ", "150.000đ", "<strong>200.000đ</strong>", `action="/admin/cards/apply"`)
	if e.cardBalance(t, 8) != 150_000 {
		t.Fatal("review saved")
	}
	apply := append(form, "nonce", nonceField.FindStringSubmatch(body)[1])

	// Submitted twice at once.
	locs := make([]string, 2)
	var wg sync.WaitGroup
	for i := range locs {
		wg.Go(func() { _, _, locs[i] = e.creditPost(c, token, "/admin/cards/apply", apply...) })
	}
	wg.Wait()
	got := strings.Join(locs, " ")
	if !strings.Contains(got, "done=saved&id=8") || !strings.Contains(got, "done=duplicate&id=8") {
		t.Error(got)
	}
	if b := e.cardBalance(t, 8); b != 200_000 {
		t.Fatal("balance", b)
	}
	// Again after a restart, which forgets the runs in RAM.
	e.dash.cardRuns = onceRuns{}
	_, _, loc := e.creditPost(c, token, "/admin/cards/apply", apply...)
	if loc != "/admin/cards?done=duplicate&id=8" || e.cardBalance(t, 8) != 200_000 {
		t.Error(loc)
	}
	mustContain(t, e.get(t, c, loc), "nothing was changed a second time", "Top up by admin", "+50.000đ")

	e.pay(t, 8, "payment:a")
	_, body, _ = e.creditPost(c, token, "/admin/cards", "id", "8", "operation", "reset")
	mustContain(t, body, "Set card ending 0806 back to 150.000đ", "101.000đ", "<strong>150.000đ</strong>")
	reset := []string{"id", "8", "operation", "reset", "nonce", nonceField.FindStringSubmatch(body)[1]}
	for _, done := range []string{"saved", "duplicate"} {
		if code, _, loc := e.creditPost(c, token, "/admin/cards/apply", reset...); code != http.StatusSeeOther || loc != "/admin/cards?done="+done+"&id=8" {
			t.Fatal(code, loc)
		}
	}
	mustContain(t, e.get(t, c, "/admin/cards?id=8"), "Balance set back by admin", "+49.000đ", "Payment monthly", "-99.000đ")
	if e.cardBalance(t, 8) != 150_000 {
		t.Error("balance", e.cardBalance(t, 8))
	}
	_, body, _ = e.creditPost(c, token, "/admin/cards", "id", "8", "operation", "reset")
	mustContain(t, body, "Nothing to change")

	logs := e.stdout.String()
	if !strings.Contains(logs, "virtual card balance changed") || strings.Contains(logs, "9999000000000806") {
		t.Error("expected a log line without the card number")
	}
}

func TestCards_BadFormsWriteNothing(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	token := e.csrf(t, c)
	nonce := strings.Repeat("a", 32)
	for _, path := range []string{"/admin/cards", "/admin/cards/apply"} {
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
			if code, _, _ := e.creditPost(c, token, path, "id", tc.id, "operation", tc.op, "amount", tc.amount, "nonce", nonce); code != tc.code {
				t.Errorf("%s %s: %d", path, name, code)
			}
		}
		if code, _, _ := e.creditPost(c, "wrong", path, "id", "1", "operation", "topup", "amount", "5", "nonce", nonce); code != http.StatusForbidden {
			t.Errorf("%s without CSRF: %d", path, code)
		}
	}
	if code, _, _ := e.creditPost(c, token, "/admin/cards/apply", "id", "1", "operation", "topup", "amount", "5", "nonce", "x"); code != http.StatusBadRequest {
		t.Error("bad nonce:", code)
	}
	if e.cardBalance(t, 1) != 100_000_000 {
		t.Error("balance changed")
	}
}

func TestVND(t *testing.T) {
	for n, want := range map[int64]string{0: "0đ", 5: "5đ", 999: "999đ", 1000: "1.000đ", -99000: "-99.000đ", 100000000: "100.000.000đ"} {
		if got := vnd(n); got != want {
			t.Errorf("vnd(%d) = %q, want %q", n, got, want)
		}
	}
}
