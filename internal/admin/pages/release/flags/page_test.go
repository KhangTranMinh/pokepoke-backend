package flags_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const loginPath = "/admin/login"

func TestFeatures_ListsEveryKeyAndShowsOne(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	body := e.Get(t, c, "/admin/release/flags")
	server.MustContain(t, body, `href="/admin/release/flags" class="active"`, "No changes yet.")
	for _, d := range flags.Definitions() {
		server.MustContain(t, body, `href="/admin/release/flags?key=`+d.Key+`"`)
	}
	server.MustContain(t, e.Get(t, c, "/admin/release/flags?key=quiz"), "Review change", "Add a user by exact email", "No users listed.", `value="0.0.0"`)
	if rec := e.Do(http.MethodGet, "/admin/release/flags?key=nope", nil, server.Cookie(c)); rec.Code != http.StatusNotFound {
		t.Errorf("unknown key: %d", rec.Code)
	}
}

func TestFeatures_SettingsAreSavedInTwoSteps(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	token := e.CSRF(t, c)
	rec := e.Do(http.MethodPost, "/admin/release/flags", server.FlagValues(token, "25"), server.Cookie(c))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	server.MustContain(t, rec.Body.String(), "Confirm the change for quiz", `<strong class="change">25%</strong>`, `<strong class="change">1.7.0</strong>`, `action="/admin/release/flags/apply"`, `name="percent" value="25"`, `name="ios" value=""`)
	if e.FlagSettings() != db.DefaultFlagValues {
		t.Fatal("review saved")
	}
	rec = e.Do(http.MethodPost, "/admin/release/flags/apply", server.FlagValues(token, "25"), server.Cookie(c), server.Header("Origin", server.BaseURL))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/release/flags?done=saved&key=quiz" {
		t.Fatalf("status %d, location %q", rec.Code, rec.Header().Get("Location"))
	}
	want := flags.Settings{Enabled: true, Android: true, MinAndroid: "1.7.0", MinIOS: "0.0.0", Percent: 25}
	if got := e.FlagSettings(); got != want {
		t.Fatalf("saved %+v", got)
	}
	server.MustContain(t, e.Get(t, c, "/admin/release/flags?key=quiz&done=saved"), "It is in effect now", "<td>admin</td>")
	server.MustContain(t, server.Text(e.Get(t, c, "/admin/release/flags?key=quiz")), "First set up: on, Android from 1.7.0, rollout 25%", "iOS: off, any version;")
	rec = e.Do(http.MethodPost, "/admin/release/flags", server.FlagValues(token, "25"), server.Cookie(c))
	server.MustContain(t, rec.Body.String(), "Nothing to change")
}

func TestFeatures_ValidationErrorsRerenderTheForm(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	token := e.CSRF(t, c)
	for _, path := range []string{"/admin/release/flags", "/admin/release/flags/apply"} {
		rec := e.Do(http.MethodPost, path, server.FlagValues(token, "150"), server.Cookie(c))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		server.MustContain(t, rec.Body.String(), "Rollout percentage must be a whole number from 0 to 100", `value="150"`, `aria-invalid="true"`)
	}
	form := server.FlagValues(token, "1")
	form.Set("key", "nope")
	if rec := e.Do(http.MethodPost, "/admin/release/flags/apply", form, server.Cookie(c)); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown key: %d", rec.Code)
	}
	if e.FlagSettings() != db.DefaultFlagValues {
		t.Error("saved an invalid form")
	}
}

func TestFeatures_UsersAreAddedAndRemovedByExactEmailInTwoSteps(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	post := func(path string, kv ...string) (int, string, string) {
		form := url.Values{"csrf": {token}, "key": {"quiz"}}
		for i := 0; i+1 < len(kv); i += 2 {
			form.Set(kv[i], kv[i+1])
		}
		rec := e.Do(http.MethodPost, path, form, server.Cookie(c))
		return rec.Code, rec.Body.String(), rec.Header().Get("Location")
	}

	code, body, _ := post("/admin/release/flags/users", "email", "ash@example.com")
	if code != http.StatusNotFound || !strings.Contains(body, "No account has exactly this email.") {
		t.Fatalf("partial email: %d", code)
	}
	code, body, _ = post("/admin/release/flags/users", "email", " Ash.Ketchum@Example.com ")
	if code != http.StatusOK {
		t.Fatalf("find: %d %s", code, body)
	}
	server.MustContain(t, body, "Add this user to quiz", "a***@example.com", `value="`+seed.FlagUser+`"`, `action="/admin/release/flags/users/apply"`)
	if strings.Contains(body, "ash.ketchum") {
		t.Error("the confirmation shows the whole email")
	}
	if _, n := e.Cfg.Flags.Settings("quiz"); n != 0 {
		t.Fatal("finding a user added them")
	}

	code, _, loc := post("/admin/release/flags/users/apply", "user_id", seed.FlagUser)
	if code != http.StatusSeeOther || loc != "/admin/release/flags?done=added&key=quiz" {
		t.Fatalf("add: %d %q", code, loc)
	}
	body = e.Get(t, c, loc)
	server.MustContain(t, body, "User added", "Ash", "a***@example.com", "Added a***@example.com")
	if strings.Contains(body, "ash.ketchum") {
		t.Error("the page shows the whole email")
	}

	code, body, _ = post("/admin/release/flags/users/remove", "user_id", seed.FlagUser)
	if code != http.StatusOK {
		t.Fatalf("review remove: %d", code)
	}
	server.MustContain(t, body, "Remove this user from quiz", `action="/admin/release/flags/users/remove/apply"`)
	code, _, loc = post("/admin/release/flags/users/remove/apply", "user_id", seed.FlagUser)
	if code != http.StatusSeeOther {
		t.Fatalf("remove: %d", code)
	}
	server.MustContain(t, e.Get(t, c, loc), "User removed", "No users listed.", "Removed a***@example.com")

	if code, _, _ = post("/admin/release/flags/users/apply", "user_id", "nobody"); code != http.StatusNotFound {
		t.Errorf("unknown user: %d", code)
	}
	if logs := e.Stdout.String(); strings.Contains(strings.ToLower(logs), "ketchum") || !strings.Contains(logs, "feature flag user changed") {
		t.Error("expected a log line naming the user id, never the email")
	}
}

var featureWrites = []string{
	"/admin/release/flags", "/admin/release/flags/apply", "/admin/release/flags/users", "/admin/release/flags/users/apply",
	"/admin/release/flags/users/remove", "/admin/release/flags/users/remove/apply",
}

func TestFeatures_MissingOrWrongCSRFTokenIs403(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	other := e.CSRF(t, e.Login(t))
	for _, path := range featureWrites {
		for name, token := range map[string]string{"missing": "", "other session": other} {
			form := server.FlagValues(token, "100")
			form.Set("user_id", seed.FlagUser)
			if rec := e.Do(http.MethodPost, path, form, server.Cookie(c)); rec.Code != http.StatusForbidden {
				t.Errorf("%s %s: status %d", path, name, rec.Code)
			}
		}
		rec := e.Do(http.MethodPost, path, server.FlagValues(e.CSRF(t, c), "100"), server.Cookie(c), server.Header("Origin", "https://evil.example"))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s foreign origin: status %d", path, rec.Code)
		}
	}
	if s, n := e.Cfg.Flags.Settings("quiz"); s != db.DefaultFlagValues || n != 0 {
		t.Errorf("saved despite 403: %+v %d", s, n)
	}
}

func TestFeatures_UnauthenticatedGoesToLogin(t *testing.T) {
	e := server.NewEnv(t)
	for _, path := range featureWrites {
		rec := e.Do(http.MethodPost, path, server.FlagValues("x", "100"))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != loginPath {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	if e.FlagSettings() != db.DefaultFlagValues {
		t.Error("saved without a session")
	}
}

func TestFeatures_DatabaseFailureIsShownWithoutDetails(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	token := e.CSRF(t, c)
	if err := e.DB.Close(); err != nil {
		t.Fatal(err)
	}
	rec := e.Do(http.MethodPost, "/admin/release/flags/apply", server.FlagValues(token, "1"), server.Cookie(c))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "sql") {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
	server.MustContain(t, e.Get(t, c, "/admin/release/flags?key=quiz"), "Could not load: users, change history")
}

func TestFeatures_WarnsWhenSwitchedOnButNobodyGetsIt(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	token := e.CSRF(t, c)
	const warning, badge = "the rollout is 0% and no user is listed", "on, nobody sees it"
	if body := e.Get(t, c, "/admin/release/flags"); strings.Contains(body, badge) {
		t.Fatal("a flag that is off needs no warning")
	}
	body := e.Do(http.MethodPost, "/admin/release/flags", server.FlagValues(token, "0"), server.Cookie(c)).Body.String()
	server.MustContain(t, body, "Confirm the change for quiz", warning)
	e.Do(http.MethodPost, "/admin/release/flags/apply", server.FlagValues(token, "0"), server.Cookie(c), server.Header("Origin", server.BaseURL))
	server.MustContain(t, e.Get(t, c, "/admin/release/flags"), badge)
	server.MustContain(t, e.Get(t, c, "/admin/release/flags?key=quiz"), warning)

	// A listed user, or any share of users, is somebody.
	seed.Ash(t, e)
	if _, err := e.Cfg.Flags.SetUser(t.Context(), "quiz", seed.FlagUser, true, "admin", ""); err != nil {
		t.Fatal(err)
	}
	if body := e.Get(t, c, "/admin/release/flags"); strings.Contains(body, badge) {
		t.Error("warned although a user is listed")
	}
}

// A stored line that can not be read is shown as it is, never as markup.
func TestFeatures_AnUnreadableHistoryLineIsShownEscaped(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	if _, err := e.DB.Write.ExecContext(t.Context(), `INSERT INTO feature_flag_history (key, action, old_value, new_value, changed_at, changed_by, request_id)
		VALUES ('quiz', 'update', '<script>alert(1)</script>', 'on=yes android=yes (min <b>) ios=no (min 0.0.0) rollout=1%', 1, 'admin', 'r')`); err != nil {
		t.Fatal(err)
	}
	body := e.Get(t, c, "/admin/release/flags")
	server.MustContain(t, body, "&lt;script&gt;alert(1)&lt;/script&gt;", "min &lt;b&gt;")
	if server.ForeignScript(body) || strings.Contains(body, "<b>)") {
		t.Error("a stored value reached the page unescaped")
	}
}
