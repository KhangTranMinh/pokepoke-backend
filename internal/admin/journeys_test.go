package admin

import (
	"database/sql"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const journeyUser = "0190c000-0000-7000-8000-000000000001"

// seedJourney makes one account with a visit on the day of the fake clock.
func (e *env) seedJourney(t *testing.T) {
	t.Helper()
	if err := e.db.CreateUser(t.Context(), db.NewUser{ID: journeyUser, Email: "walker@example.com", DisplayName: "Walker", CreatedAt: e.clk.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	steps := [][2]string{{"app_opened", "{}"}, {"screen_viewed", `{"screen":"rewards"}`}, {"screen_viewed", `{"screen":"rewards"}`},
		{"cart_added", `{"rewardId":1,"price":10}`}, {"screen_viewed", `{"screen":"cart"}`}}
	err := e.db.InTx(t.Context(), func(tx *sql.Tx) error {
		for i, s := range steps {
			at := e.clk.Now().Add(time.Duration(i-10) * time.Minute).UnixMilli()
			if _, err := db.InsertEventTx(t.Context(), tx, db.Event{ID: "e" + strconv.Itoa(i), UserID: journeyUser, InstallationID: "inst-1",
				SessionID: "sess-1", Seq: int64(i + 1), Name: s[0], Source: "client", Properties: s[1], OccurredAt: at, ReceivedAt: at}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.db.UpsertInstallation(t.Context(), db.Installation{ID: "inst-1", Platform: "android", Flavor: "dev", AppVersion: "1.5.0",
		BuildNumber: 1, OSVersion: "15", DeviceModel: "Pixel 9", Locale: "vi", PushEnabled: true, UserID: journeyUser}, e.clk.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
}

var inputs = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)

// formOf reads the hidden fields of the form posting to action.
func formOf(t *testing.T, body, action string) url.Values {
	t.Helper()
	_, rest, ok := strings.Cut(body, `action="`+action+`"`)
	if !ok {
		t.Fatalf("no form posting to %s", action)
	}
	rest, _, _ = strings.Cut(rest, "</form>")
	v := url.Values{}
	for _, m := range inputs.FindAllStringSubmatch(rest, -1) {
		v.Add(m[1], html.UnescapeString(m[2]))
	}
	return v
}

func TestJourneys_Flow(t *testing.T) {
	e := newEnv(t)
	e.seedJourney(t)
	c := e.login(t)
	body := e.get(t, c, "/admin/journeys")
	mustContain(t, body, `aria-current="page">Journeys</a>`, "<svg class=\"flow\"", "Left the app", "screen rewards · 1",
		"The diagram as a table", `<td>screen rewards</td><td>cart_added</td>`, `value="2026-12-09"`, `value="2026-12-15"`)
	if strings.Contains(body, "<script") || strings.Contains(body, "walker@") {
		t.Fatal("no scripts, no email")
	}
	back := e.get(t, c, "/admin/journeys?start=cart_added&dir=back&platform=android")
	mustContain(t, back, "Visit started", "1 before", `<td>screen rewards</td><td>cart_added</td>`)
	// Every link keeps the filters.
	mustContain(t, back, "platform=android&amp;start=cart_added&amp;to=2026-12-15&amp;view=flow", "dir=back")
	mustContain(t, e.get(t, c, "/admin/journeys?platform=ios"), "No visit in this range contains this step.")
	mustContain(t, e.get(t, c, "/admin/journeys?from=2025-01-01&to=2026-12-15"), "The range was changed to 2026-11-16")
}

func TestJourneys_Funnel(t *testing.T) {
	e := newEnv(t)
	e.seedJourney(t)
	c := e.login(t)
	body := e.get(t, c, "/admin/journeys?view=funnel")
	mustContain(t, body, "Redeem a reward", "Buy a plan", "New user", "1. screen rewards", "2. cart_added", "3. screen cart", "4. reward_redeemed", "1 min")
	body = e.get(t, c, "/admin/journeys?view=funnel&s=app_opened&s=&s=screen%3Acart&s=nonsense&window=1h")
	mustContain(t, body, "2. screen cart", "4 min", `<option value="1h" selected>`)
	mustContain(t, e.get(t, c, "/admin/journeys?view=funnel&s=app_opened"), "choose at least 2 steps")
}

func TestJourneys_OneUser(t *testing.T) {
	e := newEnv(t)
	e.seedJourney(t)
	c := e.login(t)
	body := e.get(t, c, "/admin/journeys?view=user&platform=android&from=2026-12-01")
	form := formOf(t, body, "/admin/journeys/find")
	if form.Get("view") != "user" || form.Get("platform") != "android" || form.Get("from") != "2026-12-01" {
		t.Fatal(form)
	}
	form.Set("email", "walker@example.com")
	rec := e.do(http.MethodPost, "/admin/journeys/find", form, cookie(c))
	location := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || strings.Contains(location, "walker") || !strings.Contains(location, "user="+journeyUser) ||
		!strings.Contains(location, "platform=android") || !strings.Contains(location, "from=2026-12-01") {
		t.Fatal(rec.Code, location)
	}
	body = e.get(t, c, location)
	mustContain(t, body, "Walker", "w***@example.com", "yes, notifications are on", "Pixel 9", "<strong>Visit</strong>", "screen rewards ×2",
		"2026-12-15 16:50:00", "/admin/credit?user="+journeyUser, "3 min")
	if strings.Contains(body, "walker@") {
		t.Fatal("email shown in full")
	}
	form.Set("email", "walker@example.co")
	if rec := e.do(http.MethodPost, "/admin/journeys/find", form, cookie(c)); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "No account has exactly this email.") {
		t.Fatal(rec.Code)
	}
	form.Del("csrf")
	if rec := e.do(http.MethodPost, "/admin/journeys/find", form, cookie(c)); rec.Code != http.StatusForbidden {
		t.Fatal(rec.Code)
	}
	if rec := e.do(http.MethodGet, "/admin/journeys?view=user&user=nobody", nil, cookie(c)); rec.Code != http.StatusNotFound {
		t.Fatal(rec.Code)
	}
}

func TestJourneys_DemoDataOnlyInLocalAndDev(t *testing.T) {
	paths := []string{"/admin/journeys/demo", "/admin/journeys/demo/apply", "/admin/journeys/demo/remove", "/admin/journeys/demo/remove/apply"}
	for _, name := range []string{"prod", "qa"} {
		t.Run(name+" has no such route", func(t *testing.T) {
			e := newEnv(t, func(c *Config) { c.Env = name })
			c := e.login(t)
			body := e.get(t, c, "/admin/journeys")
			if strings.Contains(body, "Demo data") || strings.Contains(body, "/admin/journeys/demo") {
				t.Fatal("the button is shown")
			}
			for _, p := range paths {
				form := url.Values{"csrf": {csrfToken(c.Value)}, "users": {"100"}, "nonce": {strings.Repeat("a", 32)}}
				for _, method := range []string{http.MethodGet, http.MethodPost} {
					if rec := e.do(method, p, form, cookie(c)); rec.Code != http.StatusNotFound {
						t.Error(method, p, rec.Code)
					}
				}
			}
			if d, err := e.dash.cfg.Journeys.DemoCounts(t.Context()); err != nil || d.Users != 0 {
				t.Fatal(d, err)
			}
		})
	}
	t.Run("local and dev need a login and the CSRF token", func(t *testing.T) {
		for _, name := range []string{"local", "dev"} {
			e := newEnv(t, func(c *Config) { c.Env = name })
			c := e.login(t)
			for _, p := range paths {
				if rec := e.do(http.MethodPost, p, url.Values{"users": {"100"}}); rec.Code != http.StatusSeeOther {
					t.Error(p, rec.Code)
				}
				if rec := e.do(http.MethodPost, p, url.Values{"users": {"100"}}, cookie(c)); rec.Code != http.StatusForbidden {
					t.Error(p, rec.Code)
				}
			}
		}
	})
}

func TestJourneys_DemoDataInTwoStepsOnceAndRemoved(t *testing.T) {
	e := newEnv(t)
	e.seedJourney(t)
	c := e.login(t)
	csrf := url.Values{"csrf": {csrfToken(c.Value)}, "view": {"funnel"}, "users": {"100"}}
	count := func() int64 {
		d, err := e.dash.cfg.Journeys.DemoCounts(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return d.Users
	}

	rec := e.do(http.MethodPost, "/admin/journeys/demo", csrf, cookie(c))
	if rec.Code != http.StatusOK || count() != 0 {
		t.Fatal("step one writes nothing", rec.Code)
	}
	confirm := formOf(t, rec.Body.String(), "/admin/journeys/demo/apply")
	for i, want := range []string{"done=made", "done=duplicate"} {
		rec := e.do(http.MethodPost, "/admin/journeys/demo/apply", confirm, cookie(c))
		if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || !strings.Contains(loc, want) || !strings.Contains(loc, "view=funnel") {
			t.Fatal(i, rec.Code, loc)
		}
	}
	if count() != 100 {
		t.Fatal(count())
	}
	// A second form does not add more.
	again := formOf(t, e.do(http.MethodPost, "/admin/journeys/demo", csrf, cookie(c)).Body.String(), "/admin/journeys/demo/apply")
	if loc := e.do(http.MethodPost, "/admin/journeys/demo/apply", again, cookie(c)).Header().Get("Location"); !strings.Contains(loc, "done=exists") || count() != 100 {
		t.Fatal(loc)
	}
	// Marked on this page, left out of the others.
	mustContain(t, e.get(t, c, "/admin/journeys?view=funnel"), "Demo data exists here (100 demo accounts)", "Review removal")
	mustContain(t, e.get(t, c, "/admin/users"), "Accounts")
	if s, err := e.db.AdminUserStats(t.Context(), e.clk.Now()); err != nil || s.Users != 1 {
		t.Fatal(s, err)
	}
	for _, bad := range []url.Values{{"csrf": csrf["csrf"], "users": {"7"}}, {"csrf": csrf["csrf"], "users": {"100"}, "nonce": {"x"}}} {
		if rec := e.do(http.MethodPost, "/admin/journeys/demo/apply", bad, cookie(c)); rec.Code != http.StatusBadRequest {
			t.Fatal(rec.Code)
		}
	}

	rec = e.do(http.MethodPost, "/admin/journeys/demo/remove", csrf, cookie(c))
	if rec.Code != http.StatusOK || count() != 100 {
		t.Fatal(rec.Code)
	}
	remove := formOf(t, rec.Body.String(), "/admin/journeys/demo/remove/apply")
	if loc := e.do(http.MethodPost, "/admin/journeys/demo/remove/apply", remove, cookie(c)).Header().Get("Location"); !strings.Contains(loc, "done=removed") || count() != 0 {
		t.Fatal(loc, count())
	}
	mustContain(t, e.get(t, c, "/admin/journeys?view=funnel&done=removed"), "Demo data removed.", "1. screen rewards")
}
