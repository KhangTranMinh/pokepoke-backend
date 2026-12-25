package admin

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

var nonceField = regexp.MustCompile(`name="nonce" value="([0-9a-f]{32})"`)

func (e *env) creditPost(c *http.Cookie, token, path string, kv ...string) (int, string, string) {
	form := url.Values{"csrf": {token}}
	for i := 0; i+1 < len(kv); i += 2 {
		form.Set(kv[i], kv[i+1])
	}
	rec := e.do(http.MethodPost, path, form, cookie(c))
	return rec.Code, rec.Body.String(), rec.Header().Get("Location")
}

func TestCredit_FindByExactEmailShowsAMaskedAccountWithoutCreatingOne(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	token := e.csrf(t, c)
	mustContain(t, e.get(t, c, "/admin/credit"), `href="/admin/credit" class="active"`, "Find an account")
	code, body, _ := e.creditPost(c, token, "/admin/credit/find", "email", "ash@example.com")
	if code != http.StatusNotFound || !strings.Contains(body, "No account has exactly this email.") {
		t.Fatalf("partial email: %d", code)
	}
	code, _, loc := e.creditPost(c, token, "/admin/credit/find", "email", " Ash.Ketchum@Example.com ")
	if code != http.StatusSeeOther || loc != "/admin/credit?user="+flagUser {
		t.Fatalf("find: %d %q", code, loc)
	}
	body = e.get(t, c, loc)
	mustContain(t, body, "Ash", "a***@example.com", "No credit account yet", "welcome gift (20)", "No entries.")
	if strings.Contains(body, "ketchum") {
		t.Error("the page shows the whole email")
	}
	if _, ok, _ := e.db.CreditAccount(t.Context(), flagUser); ok {
		t.Error("looking created an account")
	}
	if rec := e.do(http.MethodGet, "/admin/credit?user=nobody", nil, cookie(c)); rec.Code != http.StatusNotFound {
		t.Errorf("unknown user: %d", rec.Code)
	}
	if strings.Contains(strings.ToLower(e.stdout.String()), "ketchum") {
		t.Error("email in the log")
	}
}

func TestCredit_AdjustmentIsTwoStepsAndASecondSaveWritesNothing(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	token := e.csrf(t, c)
	form := []string{"user_id", flagUser, "operation", "add", "amount", "50", "note", "compensation"}
	code, body, _ := e.creditPost(c, token, "/admin/credit", form...)
	if code != http.StatusOK {
		t.Fatalf("review: %d %s", code, body)
	}
	mustContain(t, body, "Add 50 credit to Ash", "20 (welcome gift, added first)", "<strong>70</strong>", `action="/admin/credit/apply"`)
	if _, ok, _ := e.db.CreditAccount(t.Context(), flagUser); ok {
		t.Fatal("review saved")
	}
	m := nonceField.FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no nonce")
	}
	apply := append(form, "nonce", m[1])
	for i, done := range []string{"saved", "duplicate"} {
		code, _, loc := e.creditPost(c, token, "/admin/credit/apply", apply...)
		if code != http.StatusSeeOther || loc != "/admin/credit?done="+done+"&user="+flagUser {
			t.Fatalf("apply %d: %d %q", i, code, loc)
		}
		body = e.get(t, c, loc)
	}
	mustContain(t, body, "nothing was changed a second time", "Balance: <strong>70</strong>", "+50", "compensation", "admin_adjust", "welcome")
	if a, _, _ := e.db.CreditAccount(t.Context(), flagUser); a.Balance != 70 {
		t.Fatalf("balance %d", a.Balance)
	}
	if logs := e.stdout.String(); strings.Contains(logs, "ketchum") || strings.Contains(logs, "compensation") || !strings.Contains(logs, "credit adjusted") {
		t.Error("expected a log line naming the user id, never the email or the note")
	}

	_, body, _ = e.creditPost(c, token, "/admin/credit", "user_id", flagUser, "operation", "subtract", "amount", "70", "note", "undo")
	mustContain(t, body, "Take 70 credit from Ash", "<strong>0</strong>")
	nonce := nonceField.FindStringSubmatch(body)[1]
	code, _, _ = e.creditPost(c, token, "/admin/credit/apply", "user_id", flagUser, "operation", "subtract", "amount", "70", "note", "undo", "nonce", nonce)
	if code != http.StatusSeeOther {
		t.Fatalf("subtract: %d", code)
	}
	mustContain(t, e.get(t, c, "/admin/credit?user="+flagUser), "Balance: <strong>0</strong>", "-70")
}

func TestCredit_BadFormsWriteNothing(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	token := e.csrf(t, c)
	nonce := strings.Repeat("a", 32)
	for _, path := range []string{"/admin/credit", "/admin/credit/apply"} {
		for name, tc := range map[string]struct{ op, amount, note, want string }{
			"zero":       {"add", "0", "n", "from 1 to 10000"},
			"too big":    {"add", "10001", "n", "from 1 to 10000"},
			"negative":   {"add", "-5", "n", "from 1 to 10000"},
			"no note":    {"add", "5", "  ", "A note is required"},
			"long note":  {"add", "5", strings.Repeat("x", 201), "longer than 200"},
			"overdraft":  {"subtract", "21", "n", "the balance is 20"},
			"bad action": {"set", "5", "n", "unknown operation"},
		} {
			code, body, _ := e.creditPost(c, token, path, "user_id", flagUser, "operation", tc.op, "amount", tc.amount, "note", tc.note, "nonce", nonce)
			if code != http.StatusBadRequest || !strings.Contains(body, tc.want) {
				t.Errorf("%s %s: %d", path, name, code)
			}
		}
	}
	code, _, _ := e.creditPost(c, token, "/admin/credit/apply", "user_id", flagUser, "operation", "add", "amount", "5", "note", "n", "nonce", "x")
	if code != http.StatusBadRequest {
		t.Errorf("bad nonce: %d", code)
	}
	if code, _, _ = e.creditPost(c, token, "/admin/credit/apply", "user_id", "nobody", "operation", "add", "amount", "5", "note", "n", "nonce", nonce); code != http.StatusNotFound {
		t.Errorf("unknown user: %d", code)
	}
	if _, ok, _ := e.db.CreditAccount(t.Context(), flagUser); ok {
		t.Error("a rejected form wrote something")
	}
}

func TestCredit_HistoryIsPaged(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	for i := range PageSize {
		if _, err := e.dash.cfg.Credits.Adjust(t.Context(), flagUser, 1, "n", fmt.Sprintf("%032x", i), "admin", "r"); err != nil {
			t.Fatal(err)
		}
	}
	mustContain(t, e.get(t, c, "/admin/credit?user="+flagUser), "Older entries", "&amp;before=2")
	body := e.get(t, c, "/admin/credit?user="+flagUser+"&before=2")
	mustContain(t, body, "<td>welcome</td>")
	if strings.Contains(body, "Older entries") || strings.Contains(body, "<td>admin_adjust</td>") {
		t.Error("the last page has more than the oldest entry")
	}
}

func TestCredit_WritesNeedCSRFAndLogin(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	other := e.csrf(t, e.login(t))
	for _, path := range []string{"/admin/credit", "/admin/credit/find", "/admin/credit/apply"} {
		for _, token := range []string{"", "wrong", other} {
			if code, _, _ := e.creditPost(c, token, path, "user_id", flagUser, "operation", "add", "amount", "5", "note", "n"); code != http.StatusForbidden {
				t.Errorf("%s token %q: %d", path, token, code)
			}
		}
		if rec := e.do(http.MethodPost, path, url.Values{}); rec.Code != http.StatusSeeOther {
			t.Errorf("%s without login: %d", path, rec.Code)
		}
	}
}

func TestCredit_DatabaseFailureIsShownWithoutDetails(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	token := e.csrf(t, c)
	_ = e.db.Close()
	for _, path := range []string{"/admin/credit", "/admin/credit/apply"} {
		code, body, _ := e.creditPost(c, token, path, "user_id", flagUser, "operation", "add", "amount", "5", "note", "n", "nonce", strings.Repeat("a", 32))
		if code != http.StatusInternalServerError || strings.Contains(body, "sql") {
			t.Errorf("%s: %d %s", path, code, body)
		}
	}
	if code, _, _ := e.creditPost(c, token, "/admin/credit/find", "email", "ash.ketchum@example.com"); code != http.StatusInternalServerError {
		t.Errorf("find: %d", code)
	}
	if strings.Contains(e.stdout.String(), "ketchum") {
		t.Error("email in the log")
	}
}
