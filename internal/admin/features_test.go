package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const flagUser = "0190d0f2-0000-7000-8000-000000000001"

func (e *env) addAsh(t *testing.T) {
	t.Helper()
	if err := e.db.CreateUser(t.Context(), db.NewUser{ID: flagUser, Email: "ash.ketchum@example.com", DisplayName: "Ash", CreatedAt: e.clk.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
}

func flagValues(token, percent string) url.Values {
	return url.Values{"csrf": {token}, "key": {"quiz"}, "enabled": {"on"}, "android": {"on"}, "min_android": {"1.7.0"}, "min_ios": {""}, "percent": {percent}}
}

func (e *env) flagSettings() flags.Settings {
	s, _ := e.dash.cfg.Flags.Settings("quiz")
	return s
}

func TestFeatures_ListsEveryKeyAndShowsOne(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	body := e.get(t, c, "/admin/features")
	mustContain(t, body, `href="/admin/features" class="active"`, "No changes yet.")
	for _, d := range flags.Definitions() {
		mustContain(t, body, `href="/admin/features?key=`+d.Key+`"`)
	}
	mustContain(t, e.get(t, c, "/admin/features?key=quiz"), "Review change", "Add a user by exact email", "No users listed.", `value="0.0.0"`)
	if rec := e.do(http.MethodGet, "/admin/features?key=nope", nil, cookie(c)); rec.Code != http.StatusNotFound {
		t.Errorf("unknown key: %d", rec.Code)
	}
}

func TestFeatures_SettingsAreSavedInTwoSteps(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	token := e.csrf(t, c)
	rec := e.do(http.MethodPost, "/admin/features", flagValues(token, "25"), cookie(c))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	mustContain(t, rec.Body.String(), "Confirm the change for quiz", "<strong>25</strong>", "<strong>1.7.0</strong>", `action="/admin/features/apply"`, `name="percent" value="25"`, `name="ios" value=""`)
	if e.flagSettings() != db.DefaultFlagValues {
		t.Fatal("review saved")
	}
	rec = e.do(http.MethodPost, "/admin/features/apply", flagValues(token, "25"), cookie(c), header("Origin", baseURL))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/features?done=saved&key=quiz" {
		t.Fatalf("status %d, location %q", rec.Code, rec.Header().Get("Location"))
	}
	want := flags.Settings{Enabled: true, Android: true, MinAndroid: "1.7.0", MinIOS: "0.0.0", Percent: 25}
	if got := e.flagSettings(); got != want {
		t.Fatalf("saved %+v", got)
	}
	mustContain(t, e.get(t, c, "/admin/features?key=quiz&done=saved"), "It is in effect now", "on=no", "rollout=25%", "<td>admin</td>")
	rec = e.do(http.MethodPost, "/admin/features", flagValues(token, "25"), cookie(c))
	mustContain(t, rec.Body.String(), "Nothing to change")
}

func TestFeatures_ValidationErrorsRerenderTheForm(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	token := e.csrf(t, c)
	for _, path := range []string{"/admin/features", "/admin/features/apply"} {
		rec := e.do(http.MethodPost, path, flagValues(token, "150"), cookie(c))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		mustContain(t, rec.Body.String(), "Rollout percentage must be a whole number from 0 to 100", `value="150"`, `aria-invalid="true"`)
	}
	form := flagValues(token, "1")
	form.Set("key", "nope")
	if rec := e.do(http.MethodPost, "/admin/features/apply", form, cookie(c)); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown key: %d", rec.Code)
	}
	if e.flagSettings() != db.DefaultFlagValues {
		t.Error("saved an invalid form")
	}
}

func TestFeatures_UsersAreAddedAndRemovedByExactEmailInTwoSteps(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	token := e.csrf(t, c)
	post := func(path string, kv ...string) (int, string, string) {
		form := url.Values{"csrf": {token}, "key": {"quiz"}}
		for i := 0; i+1 < len(kv); i += 2 {
			form.Set(kv[i], kv[i+1])
		}
		rec := e.do(http.MethodPost, path, form, cookie(c))
		return rec.Code, rec.Body.String(), rec.Header().Get("Location")
	}

	code, body, _ := post("/admin/features/users", "email", "ash@example.com")
	if code != http.StatusNotFound || !strings.Contains(body, "No account has exactly this email.") {
		t.Fatalf("partial email: %d", code)
	}
	code, body, _ = post("/admin/features/users", "email", " Ash.Ketchum@Example.com ")
	if code != http.StatusOK {
		t.Fatalf("find: %d %s", code, body)
	}
	mustContain(t, body, "Add this user to quiz", "a***@example.com", `value="`+flagUser+`"`, `action="/admin/features/users/apply"`)
	if strings.Contains(body, "ash.ketchum") {
		t.Error("the confirmation shows the whole email")
	}
	if _, n := e.dash.cfg.Flags.Settings("quiz"); n != 0 {
		t.Fatal("finding a user added them")
	}

	code, _, loc := post("/admin/features/users/apply", "user_id", flagUser)
	if code != http.StatusSeeOther || loc != "/admin/features?done=added&key=quiz" {
		t.Fatalf("add: %d %q", code, loc)
	}
	body = e.get(t, c, loc)
	mustContain(t, body, "User added", "Ash", "a***@example.com", "added user a***@example.com")
	if strings.Contains(body, "ash.ketchum") {
		t.Error("the page shows the whole email")
	}

	code, body, _ = post("/admin/features/users/remove", "user_id", flagUser)
	if code != http.StatusOK {
		t.Fatalf("review remove: %d", code)
	}
	mustContain(t, body, "Remove this user from quiz", `action="/admin/features/users/remove/apply"`)
	code, _, loc = post("/admin/features/users/remove/apply", "user_id", flagUser)
	if code != http.StatusSeeOther {
		t.Fatalf("remove: %d", code)
	}
	mustContain(t, e.get(t, c, loc), "User removed", "No users listed.", "removed user a***@example.com")

	if code, _, _ = post("/admin/features/users/apply", "user_id", "nobody"); code != http.StatusNotFound {
		t.Errorf("unknown user: %d", code)
	}
	if logs := e.stdout.String(); strings.Contains(strings.ToLower(logs), "ketchum") || !strings.Contains(logs, "feature flag user changed") {
		t.Error("expected a log line naming the user id, never the email")
	}
}

var featureWrites = []string{
	"/admin/features", "/admin/features/apply", "/admin/features/users", "/admin/features/users/apply",
	"/admin/features/users/remove", "/admin/features/users/remove/apply",
}

func TestFeatures_MissingOrWrongCSRFTokenIs403(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	other := e.csrf(t, e.login(t))
	for _, path := range featureWrites {
		for name, token := range map[string]string{"missing": "", "other session": other} {
			form := flagValues(token, "100")
			form.Set("user_id", flagUser)
			if rec := e.do(http.MethodPost, path, form, cookie(c)); rec.Code != http.StatusForbidden {
				t.Errorf("%s %s: status %d", path, name, rec.Code)
			}
		}
		rec := e.do(http.MethodPost, path, flagValues(e.csrf(t, c), "100"), cookie(c), header("Origin", "https://evil.example"))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s foreign origin: status %d", path, rec.Code)
		}
	}
	if s, n := e.dash.cfg.Flags.Settings("quiz"); s != db.DefaultFlagValues || n != 0 {
		t.Errorf("saved despite 403: %+v %d", s, n)
	}
}

func TestFeatures_UnauthenticatedGoesToLogin(t *testing.T) {
	e := newEnv(t)
	for _, path := range featureWrites {
		rec := e.do(http.MethodPost, path, flagValues("x", "100"))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != loginPath {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	if e.flagSettings() != db.DefaultFlagValues {
		t.Error("saved without a session")
	}
}

func TestFeatures_DatabaseFailureIsShownWithoutDetails(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	token := e.csrf(t, c)
	if err := e.db.Close(); err != nil {
		t.Fatal(err)
	}
	rec := e.do(http.MethodPost, "/admin/features/apply", flagValues(token, "1"), cookie(c))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "sql") {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
	mustContain(t, e.get(t, c, "/admin/features?key=quiz"), "Could not load: users, change history")
}

func TestFeatures_WarnsWhenSwitchedOnButNobodyGetsIt(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	token := e.csrf(t, c)
	const warning, badge = "the rollout is 0% and no user is listed", "on, nobody sees it"
	if body := e.get(t, c, "/admin/features"); strings.Contains(body, badge) {
		t.Fatal("a flag that is off needs no warning")
	}
	body := e.do(http.MethodPost, "/admin/features", flagValues(token, "0"), cookie(c)).Body.String()
	mustContain(t, body, "Confirm the change for quiz", warning)
	e.do(http.MethodPost, "/admin/features/apply", flagValues(token, "0"), cookie(c), header("Origin", baseURL))
	mustContain(t, e.get(t, c, "/admin/features"), badge)
	mustContain(t, e.get(t, c, "/admin/features?key=quiz"), warning)

	// A listed user, or any share of users, is somebody.
	e.addAsh(t)
	if _, err := e.dash.cfg.Flags.SetUser(t.Context(), "quiz", flagUser, true, "admin", ""); err != nil {
		t.Fatal(err)
	}
	if body := e.get(t, c, "/admin/features"); strings.Contains(body, badge) {
		t.Error("warned although a user is listed")
	}
	if got := unseen(flags.Settings{Enabled: true, Android: true, Percent: 1}, 0); got != "" {
		t.Errorf("1%%: %q", got)
	}
	if unseen(flags.Settings{Enabled: true, Percent: 100}, 0) == "" {
		t.Error("no warning with both platforms off")
	}
}
