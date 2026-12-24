package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

var csrfInput = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

func (e *env) csrf(t *testing.T, c *http.Cookie) string {
	t.Helper()
	m := csrfInput.FindStringSubmatch(e.get(t, c, "/admin/app"))
	if m == nil {
		t.Fatal("no csrf field on the app page")
	}
	return m[1]
}

func appValues(token, platform, minVersion, latest, updateURL string) url.Values {
	return url.Values{"csrf": {token}, "platform": {platform}, "min": {minVersion}, "latest": {latest}, "url": {updateURL}}
}

func TestApp_RendersCurrentValuesAndTheNavigation(t *testing.T) {
	e := newEnv(t)
	e.seed(t) // android 1.2.0 x2, ios 1.1.0
	c := e.login(t)
	body := e.get(t, c, "/admin/app")
	mustContain(t, body, `href="/admin/app" class="active"`, "Minimum now", "0.0.0", "not set", "Review change", "No changes yet.")
	if strings.Contains(body, "use a version older than") {
		t.Error("no minimum, but a warning is shown")
	}

	e.setApp(t, appconfig.IOS, appconfig.Settings{MinVersion: "1.2.0", LatestVersion: "1.3.0", UpdateURL: "https://example.com/ios"})
	body = e.get(t, c, "/admin/app")
	mustContain(t, body,
		`value="1.2.0"`, `value="1.3.0"`, `value="https://example.com/ios"`,
		"1 active device(s) (seen in the last 30 days) use a version older than 1.2.0.",
		"0.0.0 → 1.2.0", "not set → 1.3.0", "2026-12-15 10:00:02 UTC", "<td>admin</td>")
}

func TestApp_ReviewShowsTheDeviceCountAndDiffWithoutSaving(t *testing.T) {
	e := newEnv(t)
	e.seed(t)
	c := e.login(t)
	token := e.csrf(t, c)
	rec := e.do(http.MethodPost, "/admin/app", appValues(token, "android", " 1.3.0 ", "1.3.0", "https://example.com/a"), cookie(c))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	// Both android installations (one seen 10 days ago) are on 1.2.0.
	mustContain(t, rec.Body.String(), "Confirm the change for android", "This will block <strong>2</strong>", "older than 1.3.0",
		"0.0.0", "<strong>1.3.0</strong>", `action="/admin/app/apply"`, `name="min" value="1.3.0"`)
	if got := e.dash.cfg.Apps.Policy(); got != (appconfig.Policy{}) {
		t.Errorf("review saved: %+v", got)
	}
}

func TestApp_ApplySavesAndRedirects(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	token := e.csrf(t, c)
	rec := e.do(http.MethodPost, "/admin/app/apply", appValues(token, "ios", "2.0.0", "", ""), cookie(c), header("Origin", baseURL))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/app?saved=ios" {
		t.Fatalf("status %d, location %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := e.dash.cfg.Apps.Policy().IOS; got != (appconfig.Settings{MinVersion: "2.0.0"}) {
		t.Errorf("saved %+v", got)
	}
	mustContain(t, e.get(t, c, "/admin/app?saved=ios"), "Saved the ios version gate")
	hist, err := e.db.AppConfigHistory(t.Context(), 10)
	if err != nil || len(hist) != 1 || hist[0].ChangedBy != "admin" || hist[0].RequestID == "" {
		t.Errorf("history = %+v err=%v", hist, err)
	}
	if !strings.Contains(e.stdout.String(), "app config saved") || strings.Contains(e.stdout.String(), c.Value) {
		t.Error("expected one save log line without the session token")
	}

	// Submitting the values in effect says so instead of asking to confirm.
	rec = e.do(http.MethodPost, "/admin/app", appValues(token, "ios", "2.0.0", "", ""), cookie(c))
	mustContain(t, rec.Body.String(), "Nothing to change")
}

func TestApp_MissingOrWrongCSRFTokenIs403(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	other := e.csrf(t, e.login(t)) // another session's token
	for _, path := range []string{"/admin/app", "/admin/app/apply"} {
		for name, token := range map[string]string{"missing": "", "garbage": "abc", "other session": other} {
			rec := e.do(http.MethodPost, path, appValues(token, "android", "9.0.0", "", ""), cookie(c))
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %s: status %d", path, name, rec.Code)
			}
		}
		rec := e.do(http.MethodPost, path, appValues(e.csrf(t, c), "android", "9.0.0", "", ""), cookie(c), header("Origin", "https://evil.example"))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s foreign origin: status %d", path, rec.Code)
		}
	}
	if got := e.dash.cfg.Apps.Policy(); got != (appconfig.Policy{}) {
		t.Errorf("saved despite 403: %+v", got)
	}
}

func TestApp_ValidationErrorsRerenderTheForm(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	token := e.csrf(t, c)
	for _, path := range []string{"/admin/app", "/admin/app/apply"} {
		rec := e.do(http.MethodPost, path, appValues(token, "android", "2.0.0", "1.0.0", `http://x.example/"><script>`), cookie(c))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		body := rec.Body.String()
		mustContain(t, body, "Minimum version must not be above the latest version", "Update URL must be an https:// URL", `value="2.0.0"`, `aria-invalid="true"`, "Review change")
		if strings.Contains(body, "<script>") {
			t.Error("input is not escaped")
		}
	}
	rec := e.do(http.MethodPost, "/admin/app", appValues(token, "android", "1.0", "latest", ""), cookie(c))
	mustContain(t, rec.Body.String(), "Minimum version must be MAJOR.MINOR.PATCH", "Latest version must be MAJOR.MINOR.PATCH")
	if got := e.dash.cfg.Apps.Policy(); got != (appconfig.Policy{}) {
		t.Errorf("saved invalid values: %+v", got)
	}
}

func TestApp_UnknownPlatformAndOversizedFormAreRejected(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	token := e.csrf(t, c)
	for name, form := range map[string]url.Values{
		"platform": appValues(token, "web", "1.0.0", "", ""),
		"too big":  appValues(token, "ios", "1.0.0", "", strings.Repeat("a", maxFormBytes)),
	} {
		if rec := e.do(http.MethodPost, "/admin/app/apply", form, cookie(c)); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", name, rec.Code)
		}
	}
}

func TestApp_UnauthenticatedGoesToLogin(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/admin/app", "/admin/app/apply"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			if method == http.MethodGet && path == "/admin/app/apply" {
				continue
			}
			rec := e.do(method, path, appValues("x", "ios", "9.0.0", "", ""))
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != loginPath {
				t.Errorf("%s %s: %d %q", method, path, rec.Code, rec.Header().Get("Location"))
			}
		}
	}
	if got := e.dash.cfg.Apps.Policy(); got != (appconfig.Policy{}) {
		t.Errorf("saved without a session: %+v", got)
	}
}

type failingApps struct{ AppVersions }

func (failingApps) Save(context.Context, string, appconfig.Settings, string, string) (bool, error) {
	return false, errors.New("disk full")
}

func (failingApps) History(context.Context, int) ([]db.AppConfigChange, error) {
	return nil, errors.New("disk full")
}

func TestApp_DatabaseFailuresAreShownWithoutDetails(t *testing.T) {
	e := newEnv(t)
	e.dash.cfg.Apps = failingApps{e.dash.cfg.Apps}
	c := e.login(t)
	mustContain(t, e.get(t, c, "/admin/app"), "Could not load: change history")
	token := e.csrf(t, c)
	rec := e.do(http.MethodPost, "/admin/app/apply", appValues(token, "ios", "1.0.0", "", ""), cookie(c))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "disk full") {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
	if err := e.db.Close(); err != nil {
		t.Fatal(err)
	}
	rec = e.do(http.MethodPost, "/admin/app", appValues(token, "ios", "1.0.0", "", ""), cookie(c))
	mustContain(t, rec.Body.String(), "could not be counted", "Could not load: device counts")
}
