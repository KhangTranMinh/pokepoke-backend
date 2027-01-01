package appversions_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const maxFormBytes = 8 << 10 // the limit of a dashboard form

const loginPath = "/admin/login"

func TestApp_RendersCurrentValuesAndTheNavigation(t *testing.T) {
	e := server.NewEnv(t)
	seed.Activity(t, e) // android 1.2.0 x2, ios 1.1.0
	c := e.Login(t)
	body := e.Get(t, c, "/admin/release/app-versions")
	server.MustContain(t, body, `href="/admin/release/app-versions" class="active"`, "Minimum now", "0.0.0", "not set", "Review change", "No changes yet.")
	if strings.Contains(body, "use a version older than") {
		t.Error("no minimum, but a warning is shown")
	}

	seed.App(t, e, appconfig.IOS, appconfig.Settings{MinVersion: "1.2.0", LatestVersion: "1.3.0", UpdateURL: "https://example.com/ios"})
	body = e.Get(t, c, "/admin/release/app-versions")
	server.MustContain(t, body,
		`value="1.2.0"`, `value="1.3.0"`, `value="https://example.com/ios"`,
		"1 active device(s) (seen in the last 30 days) use a version older than 1.2.0.",
		"2026-12-15 10:00:02 UTC", "<td>admin</td>")
	server.MustContain(t, server.Text(body), "Minimum version any version → 1.2.0", "Latest version not set → 1.3.0",
		"Update URL not set → https://example.com/ios", "Minimum version: 1.2.0;")
}

func TestApp_ReviewShowsTheDeviceCountAndDiffWithoutSaving(t *testing.T) {
	e := server.NewEnv(t)
	seed.Activity(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	rec := e.Do(http.MethodPost, "/admin/release/app-versions", server.AppValues(token, "android", " 1.3.0 ", "1.3.0", "https://example.com/a"), server.Cookie(c))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	// Both android installations (one seen 10 days ago) are on 1.2.0.
	server.MustContain(t, rec.Body.String(), "Confirm the change for android", "This will block <strong>2</strong>", "older than 1.3.0",
		"0.0.0", "<strong>1.3.0</strong>", `action="/admin/release/app-versions/apply"`, `name="min" value="1.3.0"`)
	if got := e.Cfg.Apps.Policy(); got != (appconfig.Policy{}) {
		t.Errorf("review saved: %+v", got)
	}
}

func TestApp_ApplySavesAndRedirects(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	token := e.CSRF(t, c)
	rec := e.Do(http.MethodPost, "/admin/release/app-versions/apply", server.AppValues(token, "ios", "2.0.0", "", ""), server.Cookie(c), server.Header("Origin", server.BaseURL))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/release/app-versions?saved=ios" {
		t.Fatalf("status %d, location %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := e.Cfg.Apps.Policy().IOS; got != (appconfig.Settings{MinVersion: "2.0.0"}) {
		t.Errorf("saved %+v", got)
	}
	server.MustContain(t, e.Get(t, c, "/admin/release/app-versions?saved=ios"), "Saved the ios version gate")
	hist, err := e.DB.AppConfigHistory(t.Context(), 10)
	if err != nil || len(hist) != 1 || hist[0].ChangedBy != "admin" || hist[0].RequestID == "" {
		t.Errorf("history = %+v err=%v", hist, err)
	}
	if !strings.Contains(e.Stdout.String(), "app config saved") || strings.Contains(e.Stdout.String(), c.Value) {
		t.Error("expected one save log line without the session token")
	}

	// Submitting the values in effect says so instead of asking to confirm.
	rec = e.Do(http.MethodPost, "/admin/release/app-versions", server.AppValues(token, "ios", "2.0.0", "", ""), server.Cookie(c))
	server.MustContain(t, rec.Body.String(), "Nothing to change")
}

func TestApp_MissingOrWrongCSRFTokenIs403(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	other := e.CSRF(t, e.Login(t)) // another session's token
	for _, path := range []string{"/admin/release/app-versions", "/admin/release/app-versions/apply"} {
		for name, token := range map[string]string{"missing": "", "garbage": "abc", "other session": other} {
			rec := e.Do(http.MethodPost, path, server.AppValues(token, "android", "9.0.0", "", ""), server.Cookie(c))
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %s: status %d", path, name, rec.Code)
			}
		}
		rec := e.Do(http.MethodPost, path, server.AppValues(e.CSRF(t, c), "android", "9.0.0", "", ""), server.Cookie(c), server.Header("Origin", "https://evil.example"))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s foreign origin: status %d", path, rec.Code)
		}
	}
	if got := e.Cfg.Apps.Policy(); got != (appconfig.Policy{}) {
		t.Errorf("saved despite 403: %+v", got)
	}
}

func TestApp_ValidationErrorsRerenderTheForm(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	token := e.CSRF(t, c)
	for _, path := range []string{"/admin/release/app-versions", "/admin/release/app-versions/apply"} {
		rec := e.Do(http.MethodPost, path, server.AppValues(token, "android", "2.0.0", "1.0.0", `http://x.example/"><script>`), server.Cookie(c))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		body := rec.Body.String()
		server.MustContain(t, body, "Minimum version must not be above the latest version", "Update URL must be an https:// URL", `value="2.0.0"`, `aria-invalid="true"`, "Review change")
		if strings.Contains(body, "<script>") {
			t.Error("input is not escaped")
		}
	}
	rec := e.Do(http.MethodPost, "/admin/release/app-versions", server.AppValues(token, "android", "1.0", "latest", ""), server.Cookie(c))
	server.MustContain(t, rec.Body.String(), "Minimum version must be MAJOR.MINOR.PATCH", "Latest version must be MAJOR.MINOR.PATCH")
	if got := e.Cfg.Apps.Policy(); got != (appconfig.Policy{}) {
		t.Errorf("saved invalid values: %+v", got)
	}
}

func TestApp_UnknownPlatformAndOversizedFormAreRejected(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	token := e.CSRF(t, c)
	for name, form := range map[string]url.Values{
		"platform": server.AppValues(token, "web", "1.0.0", "", ""),
		"too big":  server.AppValues(token, "ios", "1.0.0", "", strings.Repeat("a", maxFormBytes)),
	} {
		if rec := e.Do(http.MethodPost, "/admin/release/app-versions/apply", form, server.Cookie(c)); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", name, rec.Code)
		}
	}
}

func TestApp_UnauthenticatedGoesToLogin(t *testing.T) {
	e := server.NewEnv(t)
	for _, path := range []string{"/admin/release/app-versions", "/admin/release/app-versions/apply"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			if method == http.MethodGet && path == "/admin/release/app-versions/apply" {
				continue
			}
			rec := e.Do(method, path, server.AppValues("x", "ios", "9.0.0", "", ""))
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != loginPath {
				t.Errorf("%s %s: %d %q", method, path, rec.Code, rec.Header().Get("Location"))
			}
		}
	}
	if got := e.Cfg.Apps.Policy(); got != (appconfig.Policy{}) {
		t.Errorf("saved without a session: %+v", got)
	}
}

type failingApps struct{ admin.AppVersions }

func (failingApps) Save(context.Context, string, appconfig.Settings, string, string) (bool, error) {
	return false, errors.New("disk full")
}

func (failingApps) History(context.Context, int) ([]db.AppConfigChange, error) {
	return nil, errors.New("disk full")
}

func TestApp_DatabaseFailuresAreShownWithoutDetails(t *testing.T) {
	e := server.NewEnv(t, func(c *admin.Config) { c.Apps = failingApps{c.Apps} })
	c := e.Login(t)
	server.MustContain(t, e.Get(t, c, "/admin/release/app-versions"), "Could not load: change history")
	token := e.CSRF(t, c)
	rec := e.Do(http.MethodPost, "/admin/release/app-versions/apply", server.AppValues(token, "ios", "1.0.0", "", ""), server.Cookie(c))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "disk full") {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
	if err := e.DB.Close(); err != nil {
		t.Fatal(err)
	}
	rec = e.Do(http.MethodPost, "/admin/release/app-versions", server.AppValues(token, "ios", "1.0.0", "", ""), server.Cookie(c))
	server.MustContain(t, rec.Body.String(), "could not be counted", "Could not load: device counts")
}
