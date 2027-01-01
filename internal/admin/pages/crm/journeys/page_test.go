package journeys_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestJourneys_Flow(t *testing.T) {
	e := server.NewEnv(t)
	seed.Journey(t, e)
	c := e.Login(t)
	body := e.Get(t, c, "/admin/crm/journeys")
	server.MustContain(t, body, `aria-current="page">Journeys</a>`, "<svg class=\"flow\"", "Left the app", "screen rewards · 1",
		"The diagram as a table", `<td>screen rewards</td><td>cart_added</td>`, `value="2026-12-09"`, `value="2026-12-15"`)
	if server.ForeignScript(body) || strings.Contains(body, "walker@") {
		t.Fatal("no other scripts, no email")
	}
	back := e.Get(t, c, "/admin/crm/journeys?start=cart_added&dir=back&platform=android")
	server.MustContain(t, back, "Visit started", "1 before", `<td>screen rewards</td><td>cart_added</td>`)
	// Every link keeps the filters.
	server.MustContain(t, back, "platform=android&amp;start=cart_added&amp;to=2026-12-15&amp;view=flow", "dir=back")
	server.MustContain(t, e.Get(t, c, "/admin/crm/journeys?platform=ios"), "No visit in this range contains this step.")
	server.MustContain(t, e.Get(t, c, "/admin/crm/journeys?from=2025-01-01&to=2026-12-15"), "The range was changed to 2026-11-16")
}

func TestJourneys_Funnel(t *testing.T) {
	e := server.NewEnv(t)
	seed.Journey(t, e)
	c := e.Login(t)
	body := e.Get(t, c, "/admin/crm/journeys?view=funnel")
	server.MustContain(t, body, "Redeem a reward", "Buy a plan", "New user", "1. screen rewards", "2. cart_added", "3. screen cart", "4. reward_redeemed", "1 min")
	body = e.Get(t, c, "/admin/crm/journeys?view=funnel&s=app_opened&s=&s=screen%3Acart&s=nonsense&window=1h")
	server.MustContain(t, body, "2. screen cart", "4 min", `<option value="1h" selected>`)
	server.MustContain(t, e.Get(t, c, "/admin/crm/journeys?view=funnel&s=app_opened"), "choose at least 2 steps")
}

func TestJourneys_OneUser(t *testing.T) {
	e := server.NewEnv(t)
	seed.Journey(t, e)
	c := e.Login(t)
	body := e.Get(t, c, "/admin/crm/journeys?view=user&platform=android&from=2026-12-01")
	form := server.FormOf(t, body, "/admin/crm/journeys/find")
	if form.Get("view") != "user" || form.Get("platform") != "android" || form.Get("from") != "2026-12-01" {
		t.Fatal(form)
	}
	form.Set("email", "walker@example.com")
	rec := e.Do(http.MethodPost, "/admin/crm/journeys/find", form, server.Cookie(c))
	location := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || strings.Contains(location, "walker") || !strings.Contains(location, "user="+seed.JourneyUser) ||
		!strings.Contains(location, "platform=android") || !strings.Contains(location, "from=2026-12-01") {
		t.Fatal(rec.Code, location)
	}
	body = e.Get(t, c, location)
	server.MustContain(t, body, "Walker", "w***@example.com", "yes, notifications are on", "Pixel 9", "<strong>Visit</strong>", "screen rewards ×2",
		"2026-12-15 16:50:00", "/admin/money/credit?user="+seed.JourneyUser, "3 min")
	if strings.Contains(body, "walker@") {
		t.Fatal("email shown in full")
	}
	form.Set("email", "walker@example.co")
	if rec := e.Do(http.MethodPost, "/admin/crm/journeys/find", form, server.Cookie(c)); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "No account has exactly this email.") {
		t.Fatal(rec.Code)
	}
	form.Del("csrf")
	if rec := e.Do(http.MethodPost, "/admin/crm/journeys/find", form, server.Cookie(c)); rec.Code != http.StatusForbidden {
		t.Fatal(rec.Code)
	}
	if rec := e.Do(http.MethodGet, "/admin/crm/journeys?view=user&user=nobody", nil, server.Cookie(c)); rec.Code != http.StatusNotFound {
		t.Fatal(rec.Code)
	}
}

func TestJourneys_DemoDataOnlyInLocalAndDev(t *testing.T) {
	paths := []string{"/admin/crm/journeys/demo", "/admin/crm/journeys/demo/apply", "/admin/crm/journeys/demo/remove", "/admin/crm/journeys/demo/remove/apply"}
	for _, name := range []string{"prod", "qa"} {
		t.Run(name+" has no such route", func(t *testing.T) {
			e := server.NewEnv(t, func(c *admin.Config) { c.Env = name })
			c := e.Login(t)
			body := e.Get(t, c, "/admin/crm/journeys")
			if strings.Contains(body, "Demo data") || strings.Contains(body, "/admin/crm/journeys/demo") {
				t.Fatal("the button is shown")
			}
			for _, p := range paths {
				form := url.Values{"csrf": {auth.CSRFToken(c.Value)}, "users": {"100"}, "nonce": {strings.Repeat("a", 32)}}
				for _, method := range []string{http.MethodGet, http.MethodPost} {
					if rec := e.Do(method, p, form, server.Cookie(c)); rec.Code != http.StatusNotFound {
						t.Error(method, p, rec.Code)
					}
				}
			}
			if d, err := e.Cfg.Journeys.DemoCounts(t.Context()); err != nil || d.Users != 0 {
				t.Fatal(d, err)
			}
		})
	}
	t.Run("local and dev need a login and the CSRF token", func(t *testing.T) {
		for _, name := range []string{"local", "dev"} {
			e := server.NewEnv(t, func(c *admin.Config) { c.Env = name })
			c := e.Login(t)
			for _, p := range paths {
				if rec := e.Do(http.MethodPost, p, url.Values{"users": {"100"}}); rec.Code != http.StatusSeeOther {
					t.Error(p, rec.Code)
				}
				if rec := e.Do(http.MethodPost, p, url.Values{"users": {"100"}}, server.Cookie(c)); rec.Code != http.StatusForbidden {
					t.Error(p, rec.Code)
				}
			}
		}
	})
}

func TestJourneys_DemoDataInTwoStepsOnceAndRemoved(t *testing.T) {
	e := server.NewEnv(t)
	seed.Journey(t, e)
	c := e.Login(t)
	csrf := url.Values{"csrf": {auth.CSRFToken(c.Value)}, "view": {"funnel"}, "users": {"100"}}
	count := func() int64 {
		d, err := e.Cfg.Journeys.DemoCounts(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return d.Users
	}

	rec := e.Do(http.MethodPost, "/admin/crm/journeys/demo", csrf, server.Cookie(c))
	if rec.Code != http.StatusOK || count() != 0 {
		t.Fatal("step one writes nothing", rec.Code)
	}
	confirm := server.FormOf(t, rec.Body.String(), "/admin/crm/journeys/demo/apply")
	for i, want := range []string{"done=made", "done=duplicate"} {
		rec := e.Do(http.MethodPost, "/admin/crm/journeys/demo/apply", confirm, server.Cookie(c))
		if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || !strings.Contains(loc, want) || !strings.Contains(loc, "view=funnel") {
			t.Fatal(i, rec.Code, loc)
		}
	}
	if count() != 100 {
		t.Fatal(count())
	}
	// A second form does not add more.
	again := server.FormOf(t, e.Do(http.MethodPost, "/admin/crm/journeys/demo", csrf, server.Cookie(c)).Body.String(), "/admin/crm/journeys/demo/apply")
	if loc := e.Do(http.MethodPost, "/admin/crm/journeys/demo/apply", again, server.Cookie(c)).Header().Get("Location"); !strings.Contains(loc, "done=exists") || count() != 100 {
		t.Fatal(loc)
	}
	// Marked on this page, left out of the others.
	server.MustContain(t, e.Get(t, c, "/admin/crm/journeys?view=funnel"), "Demo data exists here (100 demo accounts)", "Review removal")
	server.MustContain(t, e.Get(t, c, "/admin/operations/users"), "Accounts")
	if s, err := e.DB.AdminUserStats(t.Context(), e.Clk.Now()); err != nil || s.Users != 1 {
		t.Fatal(s, err)
	}
	for _, bad := range []url.Values{{"csrf": csrf["csrf"], "users": {"7"}}, {"csrf": csrf["csrf"], "users": {"100"}, "nonce": {"x"}}} {
		if rec := e.Do(http.MethodPost, "/admin/crm/journeys/demo/apply", bad, server.Cookie(c)); rec.Code != http.StatusBadRequest {
			t.Fatal(rec.Code)
		}
	}

	rec = e.Do(http.MethodPost, "/admin/crm/journeys/demo/remove", csrf, server.Cookie(c))
	if rec.Code != http.StatusOK || count() != 100 {
		t.Fatal(rec.Code)
	}
	remove := server.FormOf(t, rec.Body.String(), "/admin/crm/journeys/demo/remove/apply")
	if loc := e.Do(http.MethodPost, "/admin/crm/journeys/demo/remove/apply", remove, server.Cookie(c)).Header().Get("Location"); !strings.Contains(loc, "done=removed") || count() != 0 {
		t.Fatal(loc, count())
	}
	server.MustContain(t, e.Get(t, c, "/admin/crm/journeys?view=funnel&done=removed"), "Demo data removed.", "1. screen rewards")
}
