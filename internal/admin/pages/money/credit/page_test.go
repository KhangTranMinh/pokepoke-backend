package credit_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestCredit_FindByExactEmailShowsAMaskedAccountWithoutCreatingOne(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	server.MustContain(t, e.Get(t, c, "/admin/money/credit"), `href="/admin/money/credit" class="active"`, "Find an account")
	code, body, _ := e.CreditPost(c, token, "/admin/money/credit/find", "email", "ash@example.com")
	if code != http.StatusNotFound || !strings.Contains(body, "No account has exactly this email.") {
		t.Fatalf("partial email: %d", code)
	}
	code, _, loc := e.CreditPost(c, token, "/admin/money/credit/find", "email", " Ash.Ketchum@Example.com ")
	if code != http.StatusSeeOther || loc != "/admin/money/credit?user="+seed.FlagUser {
		t.Fatalf("find: %d %q", code, loc)
	}
	body = e.Get(t, c, loc)
	server.MustContain(t, body, "Ash", "a***@example.com", "No credit account yet", "welcome gift (20)", "No entries.")
	if strings.Contains(body, "ketchum") {
		t.Error("the page shows the whole email")
	}
	if _, ok, _ := e.DB.CreditAccount(t.Context(), seed.FlagUser); ok {
		t.Error("looking created an account")
	}
	if rec := e.Do(http.MethodGet, "/admin/money/credit?user=nobody", nil, server.Cookie(c)); rec.Code != http.StatusNotFound {
		t.Errorf("unknown user: %d", rec.Code)
	}
	if strings.Contains(strings.ToLower(e.Stdout.String()), "ketchum") {
		t.Error("email in the log")
	}
}

func TestCredit_AdjustmentIsTwoStepsAndASecondSaveWritesNothing(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	form := []string{"user_id", seed.FlagUser, "operation", "add", "amount", "50", "note", "compensation"}
	code, body, _ := e.CreditPost(c, token, "/admin/money/credit", form...)
	if code != http.StatusOK {
		t.Fatalf("review: %d %s", code, body)
	}
	server.MustContain(t, body, "Add 50 credit to Ash", "20 (welcome gift, added first)", "<strong>70</strong>", `action="/admin/money/credit/apply"`)
	if _, ok, _ := e.DB.CreditAccount(t.Context(), seed.FlagUser); ok {
		t.Fatal("review saved")
	}
	m := server.NonceField.FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no nonce")
	}
	apply := append(form, "nonce", m[1])
	for i, done := range []string{"saved", "duplicate"} {
		code, _, loc := e.CreditPost(c, token, "/admin/money/credit/apply", apply...)
		if code != http.StatusSeeOther || loc != "/admin/money/credit?done="+done+"&user="+seed.FlagUser {
			t.Fatalf("apply %d: %d %q", i, code, loc)
		}
		body = e.Get(t, c, loc)
	}
	server.MustContain(t, body, "nothing was changed a second time", "Balance: <strong>70</strong>", "+50", "compensation", "admin_adjust", "welcome")
	if a, _, _ := e.DB.CreditAccount(t.Context(), seed.FlagUser); a.Balance != 70 {
		t.Fatalf("balance %d", a.Balance)
	}
	if logs := e.Stdout.String(); strings.Contains(logs, "ketchum") || strings.Contains(logs, "compensation") || !strings.Contains(logs, "credit adjusted") {
		t.Error("expected a log line naming the user id, never the email or the note")
	}

	_, body, _ = e.CreditPost(c, token, "/admin/money/credit", "user_id", seed.FlagUser, "operation", "subtract", "amount", "70", "note", "undo")
	server.MustContain(t, body, "Take 70 credit from Ash", "<strong>0</strong>")
	nonce := server.NonceField.FindStringSubmatch(body)[1]
	code, _, _ = e.CreditPost(c, token, "/admin/money/credit/apply", "user_id", seed.FlagUser, "operation", "subtract", "amount", "70", "note", "undo", "nonce", nonce)
	if code != http.StatusSeeOther {
		t.Fatalf("subtract: %d", code)
	}
	server.MustContain(t, e.Get(t, c, "/admin/money/credit?user="+seed.FlagUser), "Balance: <strong>0</strong>", "-70")
}

func TestCredit_BadFormsWriteNothing(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	nonce := strings.Repeat("a", 32)
	for _, path := range []string{"/admin/money/credit", "/admin/money/credit/apply"} {
		for name, tc := range map[string]struct{ op, amount, note, want string }{
			"zero":       {"add", "0", "n", "from 1 to 10000"},
			"too big":    {"add", "10001", "n", "from 1 to 10000"},
			"negative":   {"add", "-5", "n", "from 1 to 10000"},
			"no note":    {"add", "5", "  ", "A note is required"},
			"long note":  {"add", "5", strings.Repeat("x", 201), "longer than 200"},
			"overdraft":  {"subtract", "21", "n", "the balance is 20"},
			"bad action": {"set", "5", "n", "unknown operation"},
		} {
			code, body, _ := e.CreditPost(c, token, path, "user_id", seed.FlagUser, "operation", tc.op, "amount", tc.amount, "note", tc.note, "nonce", nonce)
			if code != http.StatusBadRequest || !strings.Contains(body, tc.want) {
				t.Errorf("%s %s: %d", path, name, code)
			}
		}
	}
	code, _, _ := e.CreditPost(c, token, "/admin/money/credit/apply", "user_id", seed.FlagUser, "operation", "add", "amount", "5", "note", "n", "nonce", "x")
	if code != http.StatusBadRequest {
		t.Errorf("bad nonce: %d", code)
	}
	if code, _, _ = e.CreditPost(c, token, "/admin/money/credit/apply", "user_id", "nobody", "operation", "add", "amount", "5", "note", "n", "nonce", nonce); code != http.StatusNotFound {
		t.Errorf("unknown user: %d", code)
	}
	if _, ok, _ := e.DB.CreditAccount(t.Context(), seed.FlagUser); ok {
		t.Error("a rejected form wrote something")
	}
}

func TestCredit_HistoryIsPaged(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	for i := range admin.PageSize {
		if _, err := e.Cfg.Credits.Adjust(t.Context(), seed.FlagUser, 1, "n", fmt.Sprintf("%032x", i), "admin", "r"); err != nil {
			t.Fatal(err)
		}
	}
	server.MustContain(t, e.Get(t, c, "/admin/money/credit?user="+seed.FlagUser), "Older entries", "&amp;before=2")
	body := e.Get(t, c, "/admin/money/credit?user="+seed.FlagUser+"&before=2")
	server.MustContain(t, body, "<td>welcome</td>")
	if strings.Contains(body, "Older entries") || strings.Contains(body, "<td>admin_adjust</td>") {
		t.Error("the last page has more than the oldest entry")
	}
}

func TestCredit_WritesNeedCSRFAndLogin(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	other := e.CSRF(t, e.Login(t))
	for _, path := range []string{"/admin/money/credit", "/admin/money/credit/find", "/admin/money/credit/apply"} {
		for _, token := range []string{"", "wrong", other} {
			if code, _, _ := e.CreditPost(c, token, path, "user_id", seed.FlagUser, "operation", "add", "amount", "5", "note", "n"); code != http.StatusForbidden {
				t.Errorf("%s token %q: %d", path, token, code)
			}
		}
		if rec := e.Do(http.MethodPost, path, url.Values{}); rec.Code != http.StatusSeeOther {
			t.Errorf("%s without login: %d", path, rec.Code)
		}
	}
}

func TestCredit_DatabaseFailureIsShownWithoutDetails(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	_ = e.DB.Close()
	for _, path := range []string{"/admin/money/credit", "/admin/money/credit/apply"} {
		code, body, _ := e.CreditPost(c, token, path, "user_id", seed.FlagUser, "operation", "add", "amount", "5", "note", "n", "nonce", strings.Repeat("a", 32))
		if code != http.StatusInternalServerError || strings.Contains(body, "sql") {
			t.Errorf("%s: %d %s", path, code, body)
		}
	}
	if code, _, _ := e.CreditPost(c, token, "/admin/money/credit/find", "email", "ash.ketchum@example.com"); code != http.StatusInternalServerError {
		t.Errorf("find: %d", code)
	}
	if strings.Contains(e.Stdout.String(), "ketchum") {
		t.Error("email in the log")
	}
}
