package admin

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/logbuf"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/machine"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/traffic"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/chat"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/images"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/quiz"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/rewards"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/jobstatus"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

const (
	testPass = "correct horse battery staple"
	baseURL  = "https://pokepoke-dev.duckdns.org"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type env struct {
	campaigns *campaign.Service
	h         http.Handler
	dash      *Handler
	clk       *fakeClock
	db        *db.DB
	logs      *logbuf.Buffer
	jobs      *jobstatus.Registry
	stdout    *bytes.Buffer
	reqs      *traffic.Recorder
	host      *fakeMachine
	images    images.Store
	cards     *fakeCards
}

type fakeMachine struct{ info machine.Info }

func (f *fakeMachine) Read() machine.Info { return f.info }

func hashOf(t *testing.T, pass string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return string(h)
}

const testWelcome = 20

func newEnv(t *testing.T, mutate ...func(*Config)) *env {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	d, err := db.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	clk := &fakeClock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}
	e := &env{clk: clk, db: d, logs: logbuf.New(logbuf.DefaultCapacity), jobs: jobstatus.New(clk), stdout: &bytes.Buffer{}}
	logger := slog.New(logbuf.NewHandler(slog.NewJSONHandler(e.stdout, nil), e.logs))
	e.reqs = traffic.New(clk)
	e.host = &fakeMachine{}
	apps, err := appconfig.NewService(t.Context(), d, clk, logger)
	if err != nil {
		t.Fatal(err)
	}
	features, err := flags.NewService(t.Context(), d, clk, logger)
	if err != nil {
		t.Fatal(err)
	}
	e.images = images.Store{Dir: t.TempDir()}
	credits := credit.NewService(d, testWelcome, clk, logger)
	quizzes := quiz.NewService(d, credits, events.NewService(d, clk), quiz.NoEntitlements{}, e.images,
		quiz.Config{DailyLimit: 10, Credit: 10, RetryCredit: 5, ImageBaseURL: baseURL + "/images"}, clk, logger)
	engine, err := chat.NewEngine(d, clk, baseURL+"/images", nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	e.cards = &fakeCards{art: testArtwork(t, true)}
	shop := rewards.NewService(d, credits, events.NewService(d, clk), rewards.NoEntitlements{}, e.cards, e.images, baseURL+"/images", clk, logger)
	gateway := payment.NewFake(d, clk, logger)
	plans := payment.NewService(d, gateway, credits, events.NewService(d, clk),
		payment.Config{BaseURL: baseURL, LinkSecret: []byte("0123456789abcdef0123456789abcdef")}, clk, logger)
	segments := segment.NewService(d, clk, segment.WithUsage(campaign.SegmentUsage))
	campaigns, err := campaign.NewService(t.Context(), d, segments, events.NewService(d, clk), clk, logger)
	if err != nil {
		t.Fatal(err)
	}
	e.campaigns = campaigns
	cfg := Config{
		Campaigns:     campaigns,
		Rewards:       shop,
		Cards:         gateway,
		Transactions:  plans,
		Subscriptions: plans,
		Chat:          engine,
		ChatCost:      1,
		Username:      "admin", PasswordHash: hashOf(t, testPass), Env: "dev", Version: "abc1234",
		BaseURL: baseURL + "/", DBPath: path, StartedAt: clk.Now().Add(-90 * time.Minute),
		PushTopics: []Topic{{Name: "random-pokemon-dev", Interval: 12 * time.Hour}},
		Credits:    credits,
		Quizzes:    quizzes,
		Journeys:   journey.NewService(d, clk),
		Segments:   segments,
		Source:     d, Apps: apps, Flags: features, Jobs: e.jobs, Logs: e.logs, Traffic: e.reqs, Machine: e.host, Clock: clk, Log: logger,
	}
	for _, m := range mutate {
		m(&cfg)
	}
	e.dash, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.h = server.NewHandlerWith(logger, d, []func(http.Handler) http.Handler{e.reqs.Middleware}, e.dash.Register)
	return e
}

type reqOpt func(*http.Request)

func header(k, v string) reqOpt { return func(r *http.Request) { r.Header.Set(k, v) } }
func ip(a string) reqOpt        { return func(r *http.Request) { r.RemoteAddr = a + ":4000" } }
func cookie(c *http.Cookie) reqOpt {
	return func(r *http.Request) { r.AddCookie(c) }
}

func (e *env) do(method, path string, form url.Values, opts ...reqOpt) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, path, body)
	req.RemoteAddr = "203.0.113.5:4000"
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, o := range opts {
		o(req)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func creds(user, pass string) url.Values {
	return url.Values{"username": {user}, "password": {pass}}
}

func (e *env) login(t *testing.T) *http.Cookie {
	t.Helper()
	rec := e.do(http.MethodPost, "/admin/login", creds("admin", testPass))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login status = %d, body %s", rec.Code, rec.Body)
	}
	return sessionCookie(t, rec)
}

func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == CookieName {
			return c
		}
	}
	t.Fatal("no session cookie in response")
	return nil
}

func (e *env) get(t *testing.T, c *http.Cookie, path string) string {
	t.Helper()
	rec := e.do(http.MethodGet, path, nil, cookie(c))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, body %s", path, rec.Code, rec.Body)
	}
	return rec.Body.String()
}

func mustContain(t *testing.T, body string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("page does not contain %q", w)
		}
	}
}

// ---- disabled / construction ----

func TestNew_RejectsAnInvalidOrEmptyHash(t *testing.T) {
	for _, bad := range []string{"", "plain", "$2a$10$short"} {
		if _, err := New(Config{PasswordHash: bad, BaseURL: baseURL}); err == nil {
			t.Errorf("hash %q accepted", bad)
		}
	}
}

func TestNew_RejectsABadBaseURL(t *testing.T) {
	if _, err := New(Config{PasswordHash: hashOf(t, "x"), BaseURL: "pokepoke"}); err == nil {
		t.Fatal("bad base url accepted")
	}
}

func TestDisabledDashboard_EveryAdminPathIs404(t *testing.T) {
	// Without a hash main registers no admin route: the router's 404 answers.
	h := server.NewHandler(slog.New(slog.NewTextHandler(io.Discard, nil)), fakeCatalog{})
	for _, p := range []string{"/admin", "/admin/", "/admin/login", "/admin/devices", "/admin/logs", "/admin/static/style.css", "/admin/static/admin.js"} {
		for _, m := range []string{http.MethodGet, http.MethodPost} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(m, p, nil))
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s %s = %d, want 404", m, p, rec.Code)
			}
		}
	}
}

type fakeCatalog struct{}

func (fakeCatalog) CatalogSynced(context.Context) (bool, error) { return true, nil }

// ---- access control ----

func TestUnauthenticated_PagesRedirectToLogin(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{"/admin", "/admin/", "/admin/devices", "/admin/users", "/admin/push", "/admin/traffic", "/admin/logs", "/admin/logs?id=1"} {
		rec := e.do(http.MethodGet, p, nil)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
			t.Errorf("GET %s = %d -> %q, want 303 -> /admin/login", p, rec.Code, rec.Header().Get("Location"))
		}
	}
}

func TestUnknownCookieAndGarbageCookieAreNotLoggedIn(t *testing.T) {
	e := newEnv(t)
	for _, v := range []string{"", "nope", strings.Repeat("a", 43)} {
		rec := e.do(http.MethodGet, "/admin", nil, cookie(&http.Cookie{Name: CookieName, Value: v}))
		if rec.Code != http.StatusSeeOther {
			t.Errorf("cookie %q: status %d, want 303", v, rec.Code)
		}
	}
}

func TestUnknownAdminPathIs404(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	if rec := e.do(http.MethodGet, "/admin/nope", nil, cookie(c)); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestLoginForm_RendersWithSecurityHeaders(t *testing.T) {
	e := newEnv(t)
	rec := e.do(http.MethodGet, "/admin/login", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	mustContain(t, rec.Body.String(), `name="username"`, `name="password"`, `action="/admin/login"`)
	wantHeaders := map[string]string{
		"Cache-Control":           "no-store",
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "default-src 'self'; style-src 'self' 'unsafe-inline'",
		"Referrer-Policy":         "same-origin",
		"X-Content-Type-Options":  "nosniff",
	}
	for k, v := range wantHeaders {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q", ct)
	}
}

func TestSecurityHeadersAreOnEveryAdminPage(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	for _, p := range []string{"/admin", "/admin/devices", "/admin/push", "/admin/logs", "/admin/static/style.css", "/admin/static/admin.js"} {
		rec := e.do(http.MethodGet, p, nil, cookie(c))
		for _, k := range []string{"Cache-Control", "X-Frame-Options", "Content-Security-Policy", "Referrer-Policy"} {
			if rec.Header().Get(k) == "" {
				t.Errorf("%s: missing %s", p, k)
			}
		}
	}
}

func TestStyleSheetIsServedWithoutLogin(t *testing.T) {
	e := newEnv(t)
	rec := e.do(http.MethodGet, "/admin/static/style.css", nil)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") || rec.Body.Len() == 0 {
		t.Fatalf("css: %d %q len %d", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
}

// ---- login ----

func TestLogin_WrongUsernameAndWrongPasswordGiveTheSameAnswer(t *testing.T) {
	e := newEnv(t)
	a := e.do(http.MethodPost, "/admin/login", creds("root", testPass), ip("198.51.100.1"))
	b := e.do(http.MethodPost, "/admin/login", creds("admin", "wrong"), ip("198.51.100.2"))
	if a.Code != http.StatusUnauthorized || b.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d / %d, want 401", a.Code, b.Code)
	}
	if a.Body.String() != b.Body.String() {
		t.Fatal("wrong username and wrong password are distinguishable")
	}
	mustContain(t, a.Body.String(), "Invalid username or password")
	for _, rec := range []*httptest.ResponseRecorder{a, b} {
		if len(rec.Result().Cookies()) != 0 {
			t.Fatal("a failed login set a cookie")
		}
	}
}

func TestLogin_SuccessSetsASecureHttpOnlyStrictCookieForTwelveHours(t *testing.T) {
	e := newEnv(t)
	rec := e.do(http.MethodPost, "/admin/login", creds("admin", testPass))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin" {
		t.Fatalf("login = %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
	c := sessionCookie(t, rec)
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/admin" || c.MaxAge != 12*3600 {
		t.Fatalf("cookie = %+v", c)
	}
	if len(c.Value) != 43 { // 32 random bytes, base64url without padding
		t.Fatalf("token length = %d, want 43", len(c.Value))
	}
	if body := e.get(t, c, "/admin"); !strings.Contains(body, "Overview") {
		t.Fatal("overview not shown after login")
	}
}

func TestLogin_CookieIsNotSecureOverPlainHTTPBaseURL(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.BaseURL = "http://127.0.0.1:8080" })
	rec := e.do(http.MethodPost, "/admin/login", creds("admin", testPass), header("Origin", "http://127.0.0.1:8080"))
	if c := sessionCookie(t, rec); c.Secure {
		t.Fatal("cookie is Secure although the base URL is http")
	}
}

func TestLogin_EveryLoginGetsAFreshToken(t *testing.T) {
	e := newEnv(t)
	a := sessionCookie(t, e.do(http.MethodPost, "/admin/login", creds("admin", testPass), ip("198.51.100.1")))
	b := sessionCookie(t, e.do(http.MethodPost, "/admin/login", creds("admin", testPass), ip("198.51.100.2")))
	if a.Value == b.Value {
		t.Fatal("two logins share a token")
	}
}

func TestLogin_CustomUsernameIsHonoured(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.Username = "boss" })
	if rec := e.do(http.MethodPost, "/admin/login", creds("admin", testPass)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("default username accepted: %d", rec.Code)
	}
	if rec := e.do(http.MethodPost, "/admin/login", creds("boss", testPass), ip("198.51.100.9")); rec.Code != http.StatusSeeOther {
		t.Fatalf("configured username rejected: %d", rec.Code)
	}
}

func TestLogin_FormWhileLoggedInRedirectsToOverview(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	rec := e.do(http.MethodGet, "/admin/login", nil, cookie(c))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin" {
		t.Fatalf("status = %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestLogin_SessionExpiresAfterTwelveHours(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	e.clk.Advance(12*time.Hour - time.Second)
	e.get(t, c, "/admin")
	e.clk.Advance(2 * time.Second)
	if rec := e.do(http.MethodGet, "/admin", nil, cookie(c)); rec.Code != http.StatusSeeOther {
		t.Fatalf("status after 12h = %d, want 303", rec.Code)
	}
}

func TestLogout_EndsTheSessionAndClearsTheCookie(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	rec := e.do(http.MethodPost, "/admin/logout", url.Values{}, cookie(c))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
		t.Fatalf("logout = %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
	if cleared := sessionCookie(t, rec); cleared.MaxAge >= 0 || cleared.Value != "" {
		t.Fatalf("cookie not cleared: %+v", cleared)
	}
	if rec := e.do(http.MethodGet, "/admin", nil, cookie(c)); rec.Code != http.StatusSeeOther {
		t.Fatalf("old cookie still works: %d", rec.Code)
	}
}

func TestLogout_GETIsNotAllowed(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	if rec := e.do(http.MethodGet, "/admin/logout", nil, cookie(c)); rec.Code == http.StatusOK || rec.Code == http.StatusSeeOther {
		t.Fatalf("GET /admin/logout = %d", rec.Code)
	}
	e.get(t, c, "/admin") // still logged in
}

func TestLogin_SixWrongPasswordsInARowGet429(t *testing.T) {
	e := newEnv(t)
	for i := 1; i <= 5; i++ {
		if rec := e.do(http.MethodPost, "/admin/login", creds("admin", "wrong")); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i, rec.Code)
		}
	}
	rec := e.do(http.MethodPost, "/admin/login", creds("admin", "wrong"))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("attempt 6 = %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	// Even the right password is refused while limited.
	if rec := e.do(http.MethodPost, "/admin/login", creds("admin", testPass)); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("correct password while limited = %d, want 429", rec.Code)
	}
	// Another IP is not affected; the same IP recovers after the window.
	if rec := e.do(http.MethodPost, "/admin/login", creds("admin", testPass), ip("198.51.100.77")); rec.Code != http.StatusSeeOther {
		t.Fatalf("other IP = %d, want 303", rec.Code)
	}
	e.clk.Advance(time.Minute + time.Second)
	if rec := e.do(http.MethodPost, "/admin/login", creds("admin", testPass)); rec.Code != http.StatusSeeOther {
		t.Fatalf("after a minute = %d, want 303", rec.Code)
	}
}

func TestLogin_RateLimitUsesForwardedIPOnlyWhenTheProxyIsTrusted(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.TrustProxy = true })
	for i := 0; i < 6; i++ {
		e.do(http.MethodPost, "/admin/login", creds("admin", "wrong"), ip("127.0.0.1"), header("X-Forwarded-For", "198.51.100.1"))
	}
	if rec := e.do(http.MethodPost, "/admin/login", creds("admin", "wrong"), ip("127.0.0.1"), header("X-Forwarded-For", "198.51.100.1")); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("same forwarded IP = %d, want 429", rec.Code)
	}
	if rec := e.do(http.MethodPost, "/admin/login", creds("admin", "wrong"), ip("127.0.0.1"), header("X-Forwarded-For", "198.51.100.2")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("other forwarded IP = %d, want 401", rec.Code)
	}
}

// ---- CSRF ----

func TestPOST_ForeignOriginIs403(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	tests := []struct {
		name, path string
		opts       []reqOpt
	}{
		{"login with a foreign Origin", "/admin/login", []reqOpt{header("Origin", "https://evil.example")}},
		{"login with Origin null", "/admin/login", []reqOpt{header("Origin", "null")}},
		{"login with Origin null from a cross-site fetch", "/admin/login", []reqOpt{header("Origin", "null"), header("Sec-Fetch-Site", "cross-site")}},
		{"login with Origin null from a same-site (sibling) fetch", "/admin/login", []reqOpt{header("Origin", "null"), header("Sec-Fetch-Site", "same-site")}},
		{"login with a cross-site fetch", "/admin/login", []reqOpt{header("Sec-Fetch-Site", "cross-site")}},
		{"login with a same-site (sibling) fetch", "/admin/login", []reqOpt{header("Sec-Fetch-Site", "same-site")}},
		{"logout with a foreign Origin", "/admin/logout", []reqOpt{header("Origin", "http://pokepoke-dev.duckdns.org"), cookie(c)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.do(http.MethodPost, tt.path, creds("admin", testPass), tt.opts...)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
			if len(rec.Result().Cookies()) != 0 {
				t.Fatal("a rejected POST set a cookie")
			}
		})
	}
	e.get(t, c, "/admin") // the rejected logout did not end the session
}

func TestPOST_MatchingOriginIsAccepted(t *testing.T) {
	e := newEnv(t)
	rec := e.do(http.MethodPost, "/admin/login", creds("admin", testPass), header("Origin", baseURL), header("Sec-Fetch-Site", "same-origin"))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
}

// A browser posting the login form under a no-referrer policy sends
// "Origin: null"; the browser-set Sec-Fetch-Site still proves it is same-origin.
func TestPOST_NullOriginFromSameOriginFetchIsAccepted(t *testing.T) {
	e := newEnv(t)
	rec := e.do(http.MethodPost, "/admin/login", creds("admin", testPass), header("Origin", "null"), header("Sec-Fetch-Site", "same-origin"))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
}

// ---- pages ----

func (e *env) setApp(t *testing.T, platform string, s appconfig.Settings) {
	t.Helper()
	if _, err := e.dash.cfg.Apps.Save(t.Context(), platform, s, "admin", "test"); err != nil {
		t.Fatal(err)
	}
}

func (e *env) seed(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	now := e.clk.Now().UnixMilli()
	if err := e.db.ApplyCatalog(ctx, []db.CatalogItem{{ID: 1, Name: "bulbasaur"}, {ID: 25, Name: "pikachu"}}, now); err != nil {
		t.Fatal(err)
	}
	if err := e.db.SetImageStatus(ctx, 1, "cached"); err != nil {
		t.Fatal(err)
	}
	hour := int64(time.Hour / time.Millisecond)
	for _, in := range []db.Installation{
		{ID: "00000000-0000-4000-8000-000000000001", Platform: "android", Flavor: "dev", AppVersion: "1.2.0", BuildNumber: 12, OSVersion: "Android 15", DeviceModel: "Pixel 9", Locale: "en", PushEnabled: true},
		{ID: "00000000-0000-4000-8000-000000000002", Platform: "ios", Flavor: "prod", AppVersion: "1.1.0", BuildNumber: 9, OSVersion: "iOS 19", DeviceModel: "iPhone <script>alert(1)</script>", Locale: "vi"},
	} {
		if err := e.db.UpsertInstallation(ctx, in, now-2*hour); err != nil {
			t.Fatal(err)
		}
	}
	// An old one (10 days): only in the 30-day column.
	old := db.Installation{ID: "00000000-0000-4000-8000-000000000003", Platform: "android", Flavor: "dev", AppVersion: "1.2.0", BuildNumber: 12, OSVersion: "Android 14", DeviceModel: "Galaxy S", Locale: "en"}
	if err := e.db.UpsertInstallation(ctx, old, now-10*24*hour); err != nil {
		t.Fatal(err)
	}
	slot := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC).UnixMilli()
	for i, st := range []string{db.PushSent, db.PushFailed} {
		s := slot - int64(i)*12*hour
		if _, err := e.db.BeginPushSend(ctx, "random-pokemon-dev", s, 25, now); err != nil {
			t.Fatal(err)
		}
		mid := ""
		if st == db.PushSent {
			mid = "projects/p/messages/0:abc"
		}
		if err := e.db.FinishPushSend(ctx, "random-pokemon-dev", s, st, mid, now); err != nil {
			t.Fatal(err)
		}
	}
	e.jobs.Start("catalog sync")
	e.clk.Advance(2 * time.Second)
	e.jobs.Finish("catalog sync", nil)
	e.jobs.Start(push.JobName("random-pokemon-dev"))
	e.jobs.Finish(push.JobName("random-pokemon-dev"), fmt.Errorf("fcm exploded"))
	e.jobs.SetNext(push.JobName("random-pokemon-dev"), time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC))
}

func TestOverview_ShowsServerCatalogDevicesPushAndJobs(t *testing.T) {
	e := newEnv(t)
	e.seed(t)
	c := e.login(t)
	body := e.get(t, c, "/admin")
	mustContain(t, body,
		"Overview", "abc1234", "dev", "1 h 30 min", // version, env, uptime (seed advances the clock 2s)
		"ready", // /health/ready
		"Pokémon", "Images cached", "http-equiv=\"refresh\" content=\"30\"",
		"catalog sync", "push random-pokemon-dev", "fcm exploded", "2026-12-15 12:00:00 UTC",
		"Active devices, 24 hours", "Push sent, 24 hours",
	)
	if strings.Contains(body, ">not ready<") {
		t.Error("catalog was synced but the page says not ready")
	}
}

func TestOverview_NotReadyBeforeTheFirstSync(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	mustContain(t, e.get(t, c, "/admin"), "not ready", "No jobs registered")
}

func TestOverview_NavigationAndLogoutFormAreProtected(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	body := e.get(t, c, "/admin")
	mustContain(t, body, `href="/admin/devices"`, `href="/admin/push"`, `href="/admin/logs"`, `<form method="post" action="/admin/logout"`)
	if strings.Contains(body, `href="/admin/logout"`) {
		t.Error("logout must be a POST form, not a link")
	}
}

func TestDevices_ShowsCountsTableAndEscapesValues(t *testing.T) {
	e := newEnv(t)
	e.seed(t)
	c := e.login(t)
	body := e.get(t, c, "/admin/devices")
	mustContain(t, body, "Pixel 9", "Android 15", "1.2.0 (12)", "Galaxy S", "iOS 19", "&lt;script&gt;alert(1)&lt;/script&gt;")
	if strings.Contains(body, "<script>alert(1)") {
		t.Fatal("device model is not HTML-escaped")
	}
	for _, leak := range []string{"@", "user_id", "userId"} {
		if strings.Contains(body, leak) {
			t.Errorf("devices page leaks %q", leak)
		}
	}
	// android/dev 1.2.0: 1 in 24h, 1 in 7d, 2 in 30d.
	mustContain(t, body, "<td>android</td><td>dev</td><td>1.2.0</td><td>1</td><td>1</td><td>2</td>")
}

func TestOverview_ShowsTheAppVersionGate(t *testing.T) {
	e := newEnv(t)
	e.setApp(t, appconfig.Android, appconfig.Settings{MinVersion: "1.6.0", LatestVersion: "1.7.0", UpdateURL: "https://example.com/store"})
	body := e.get(t, e.login(t), "/admin")
	mustContain(t, body, "Minimum version, android", ">1.6.0<", ">1.7.0<", "https://example.com/store",
		"Minimum version, ios", ">0.0.0<", "not set")
}

func TestDevices_MarksInstallationsBelowTheMinimum(t *testing.T) {
	const marker = ">below min</span>"
	e := newEnv(t)
	e.setApp(t, appconfig.IOS, appconfig.Settings{MinVersion: "1.2.0"})
	e.seed(t) // ios 1.1.0, android 1.2.0
	c := e.login(t)
	if got := strings.Count(e.get(t, c, "/admin/devices"), marker); got != 1 {
		t.Errorf("marked rows = %d, want 1 (the ios 1.1.0 one)", got)
	}
	if strings.Contains(e.get(t, c, "/admin/devices?platform=android"), marker) {
		t.Error("android has no minimum but a row is marked")
	}
}

func TestDevices_FiltersByPlatformAndFlavor(t *testing.T) {
	e := newEnv(t)
	e.seed(t)
	c := e.login(t)
	ios := e.get(t, c, "/admin/devices?platform=ios")
	if !strings.Contains(ios, "iOS 19") || strings.Contains(ios, "Pixel 9") {
		t.Error("platform filter does not filter")
	}
	prod := e.get(t, c, "/admin/devices?flavor=prod")
	if !strings.Contains(prod, "iOS 19") || strings.Contains(prod, "Pixel 9") {
		t.Error("flavor filter does not filter")
	}
	both := e.get(t, c, "/admin/devices?platform=android&flavor=prod")
	if !strings.Contains(both, "No installations") {
		t.Error("combined filter should be empty")
	}
	// Unknown values are ignored rather than echoed or sent to SQL.
	junk := e.get(t, c, "/admin/devices?platform=%27%3Bdrop&flavor=zzz")
	if !strings.Contains(junk, "Pixel 9") || strings.Contains(junk, "drop") {
		t.Error("unknown filter value was not ignored")
	}
}

func TestDevices_Pagination(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	now := e.clk.Now().UnixMilli()
	for i := 0; i < PageSize+5; i++ {
		in := db.Installation{ID: fmt.Sprintf("10000000-0000-4000-8000-%012d", i), Platform: "android", Flavor: "dev", AppVersion: "1.0.0", BuildNumber: 1, OSVersion: "o", DeviceModel: fmt.Sprintf("model-%03d", i), Locale: "en"}
		if err := e.db.UpsertInstallation(t.Context(), in, now-int64(i)*1000); err != nil {
			t.Fatal(err)
		}
	}
	p1 := e.get(t, c, "/admin/devices?platform=android")
	mustContain(t, p1, "model-000", "Page 1 of 2", "55 rows", `href="/admin/devices?page=2&amp;platform=android"`)
	if strings.Contains(p1, "model-054") {
		t.Error("page 1 shows page 2 rows")
	}
	p2 := e.get(t, c, "/admin/devices?platform=android&page=2")
	mustContain(t, p2, "model-054", "Page 2 of 2", `href="/admin/devices?platform=android"`)
	if strings.Contains(p2, "model-000") {
		t.Error("page 2 shows page 1 rows")
	}
	// A page far past the end and a junk page number do not fail.
	e.get(t, c, "/admin/devices?page=999")
	mustContain(t, e.get(t, c, "/admin/devices?page=-3"), "Page 1 of")
}

func TestPush_ShowsTopicsCountsAndSends(t *testing.T) {
	e := newEnv(t)
	e.seed(t)
	c := e.login(t)
	body := e.get(t, c, "/admin/push")
	mustContain(t, body, "random-pokemon-dev", "<td>12 h</td>", "2026-12-15 12:00:00 UTC", "#25 pikachu", "projects/p/messages/0:abc", "failed", "sent")
	mustContain(t, body,
		`<dt>Sent</dt><dd class="value">1</dd>`,
		`<div class="kpi bad"><dt>Failed</dt><dd class="value">1</dd>`,
		`<dd class="value">50%</dd>`,
	)
	failed := e.get(t, c, "/admin/push?status=failed")
	if strings.Contains(failed, "projects/p/messages/0:abc") {
		t.Error("status filter does not filter")
	}
	other := e.get(t, c, "/admin/push?topic=random-pokemon-prod")
	mustContain(t, other, "projects/p/messages/0:abc") // unknown topic is ignored, not an empty list
}

func TestPush_DisabledShowsANote(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.PushTopics = nil })
	c := e.login(t)
	mustContain(t, e.get(t, c, "/admin/push"), "Push is disabled")
}

func TestLogs_ShowNewestFirstAndFilter(t *testing.T) {
	e := newEnv(t)
	log := slog.New(logbuf.NewHandler(slog.NewJSONHandler(io.Discard, nil), e.logs))
	log.Info("first line", "requestId", "req-a")
	log.Warn("second line", "requestId", "req-b")
	log.Error("third line <b>bold</b>", "requestId", "req-a")
	c := e.login(t)
	body := e.get(t, c, "/admin/logs")
	if i, j := strings.Index(body, "third line"), strings.Index(body, "first line"); i < 0 || j < 0 || i > j {
		t.Error("log is not newest first")
	}
	if strings.Contains(body, "<b>bold</b>") {
		t.Error("log message is not HTML-escaped")
	}
	warn := e.get(t, c, "/admin/logs?level=WARN")
	if strings.Contains(warn, "first line") || !strings.Contains(warn, "second line") || !strings.Contains(warn, "third line") {
		t.Error("level filter is wrong")
	}
	byReq := e.get(t, c, "/admin/logs?requestId=req-b")
	if !strings.Contains(byReq, "second line") || strings.Contains(byReq, "third line") {
		t.Error("request id filter is wrong")
	}
	bySub := e.get(t, c, "/admin/logs?q=FIRST")
	if !strings.Contains(bySub, "first line") || strings.Contains(bySub, "second line") {
		t.Error("substring filter is wrong")
	}
}

func TestLogs_DetailShowsTheFullJSONLine(t *testing.T) {
	e := newEnv(t)
	slog.New(logbuf.NewHandler(slog.NewJSONHandler(io.Discard, nil), e.logs)).Info("needle", "answer", 42)
	c := e.login(t)
	list := e.get(t, c, "/admin/logs?q=needle")
	if !strings.Contains(list, `href="/admin/logs?id=1&amp;q=needle"`) {
		t.Fatalf("no detail link in %s", list)
	}
	detail := e.get(t, c, "/admin/logs?id=1&q=needle")
	mustContain(t, detail, "Line 1", "&#34;answer&#34;: 42", "&#34;msg&#34;: &#34;needle&#34;")
	// An id that is gone or junk shows no detail and does not fail.
	if strings.Contains(e.get(t, c, "/admin/logs?id=999999"), "Line 999999") {
		t.Error("detail for a missing line")
	}
	e.get(t, c, "/admin/logs?id=abc")
}

func TestLogs_ShowTheDashboardsOwnLoginEventsWithoutAnyPassword(t *testing.T) {
	e := newEnv(t)
	e.do(http.MethodPost, "/admin/login", creds("someone", "hunter2-wrong"))
	e.do(http.MethodPost, "/admin/login", creds("admin", testPass), ip("198.51.100.8"))
	c := e.login(t)
	_ = c
	body := e.get(t, e.login2(t), "/admin/logs")
	mustContain(t, body, "admin login failed", "admin login ok")
	for _, secret := range []string{"hunter2-wrong", testPass, "someone", e.dash.cfg.PasswordHash} {
		if strings.Contains(body, secret) || strings.Contains(e.stdout.String(), secret) {
			t.Errorf("a secret leaked into the logs: %q", secret)
		}
	}
}

// login2 logs in from a fresh IP so earlier attempts do not hit the rate limit.
func (e *env) login2(t *testing.T) *http.Cookie {
	t.Helper()
	return sessionCookie(t, e.do(http.MethodPost, "/admin/login", creds("admin", testPass), ip("198.51.100.99")))
}

func TestPages_ShowALoadErrorBannerWhenTheDatabaseFails(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	_ = e.db.Close()
	rec := e.do(http.MethodGet, "/admin", nil, cookie(c))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want the page to still render", rec.Code)
	}
	mustContain(t, rec.Body.String(), "Could not load:")
	if strings.Contains(rec.Body.String(), "sql:") {
		t.Error("raw database error shown to the browser")
	}
}

// ---- helpers ----

func TestAttemptLimiter_SlidingWindow(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	l := newAttemptLimiter(clk, 3, time.Minute)
	for i := 0; i < 3; i++ {
		if _, ok := l.allow("a"); !ok {
			t.Fatalf("attempt %d refused", i+1)
		}
		clk.Advance(10 * time.Second)
	}
	wait, ok := l.allow("a")
	if ok || wait != 30*time.Second {
		t.Fatalf("4th attempt: ok=%v wait=%v, want refused for 30s", ok, wait)
	}
	if _, ok := l.allow("b"); !ok {
		t.Fatal("other key refused")
	}
	clk.Advance(30 * time.Second) // the first attempt (t=0) leaves the window at t=60s
	if _, ok := l.allow("a"); !ok {
		t.Fatal("attempt after the oldest left the window refused")
	}
}

func TestSessions_ValidUntilExpiryAndDeletable(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	s := newSessions(clk)
	tok, err := s.create()
	if err != nil {
		t.Fatal(err)
	}
	if !s.valid(tok) || s.valid("") || s.valid(tok+"x") {
		t.Fatal("validity wrong")
	}
	s.delete(tok)
	if s.valid(tok) {
		t.Fatal("deleted session still valid")
	}
	tok, _ = s.create()
	clk.Advance(SessionTTL)
	if s.valid(tok) {
		t.Fatal("expired session valid")
	}
	if tok2, _ := s.create(); len(s.m) != 1 || !s.valid(tok2) {
		t.Fatalf("expired sessions were not swept: %d", len(s.m))
	}
}

func TestNewPager(t *testing.T) {
	q := url.Values{"flavor": {"dev"}}
	tests := []struct {
		name       string
		page       int
		total      int64
		wantPages  int
		prev, next string
	}{
		{"empty", 1, 0, 1, "", ""},
		{"exactly one page", 1, PageSize, 1, "", ""},
		{"first of two", 1, PageSize + 1, 2, "", "/admin/x?flavor=dev&page=2"},
		{"last of two", 2, PageSize + 1, 2, "/admin/x?flavor=dev", ""},
		{"middle", 2, 3 * PageSize, 3, "/admin/x?flavor=dev", "/admin/x?flavor=dev&page=3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newPager("/admin/x", q, tt.page, tt.total)
			if p.Pages != tt.wantPages || p.PrevURL != tt.prev || p.NextURL != tt.next {
				t.Fatalf("pager = %+v", p)
			}
		})
	}
}

func TestStylesheet_IsCacheableAndLinkedByVersion(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.Version = "abc 1&2" })
	c := e.login(t)

	css := e.do(http.MethodGet, "/admin/static/style.css?v=abc", nil)
	if got, want := css.Header().Get("Cache-Control"), "public, max-age=31536000, immutable"; css.Code != http.StatusOK || got != want {
		t.Fatalf("status %d, Cache-Control = %q, want %q", css.Code, got, want)
	}
	if css.Header().Get("X-Content-Type-Options") != "nosniff" || css.Header().Get("Content-Security-Policy") == "" {
		t.Errorf("security headers missing on the stylesheet: %v", css.Header())
	}
	for _, p := range []string{"/admin", "/admin/devices", "/admin/push", "/admin/logs"} {
		rec := e.do(http.MethodGet, p, nil, cookie(c))
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q, want no-store", p, got)
		}
		mustContain(t, rec.Body.String(), `href="/admin/static/style.css?v=abc%201%262"`)
	}
	login := e.do(http.MethodGet, "/admin/login", nil)
	if got := login.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("login: Cache-Control = %q, want no-store", got)
	}
	mustContain(t, login.Body.String(), `/admin/static/style.css?v=`)
}

func TestTraffic_ShowsRoutesChartAndExcludesTheDashboard(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	mustContain(t, e.get(t, c, "/admin/traffic"), "No requests yet.", "counting since")

	e.do(http.MethodGet, "/health/live", nil)
	e.do(http.MethodGet, "/nope", nil)
	e.reqs.Record("GET /v1/pokemon", http.StatusInternalServerError, 40*time.Millisecond)
	body := e.get(t, c, "/admin/traffic")
	mustContain(t, body, "GET /health/live", "(unmatched)", "GET /v1/pokemon", `class="pill bad">100.0%`, "≤ 50 ms",
		"Dec 15 10:00–11:00 UTC: 3 requests, 1 4xx, 1 5xx", `class="col-bad"`, "Peak: 3 requests")
	if strings.Contains(body, "GET /admin") {
		t.Error("the dashboard's own requests are counted")
	}
	e.clk.Advance(25 * time.Hour)
	c = e.login(t)
	if strings.Contains(e.get(t, c, "/admin/traffic"), "counting since") {
		t.Error("partial note after 24 hours")
	}
}

func TestRatePct(t *testing.T) {
	for _, tc := range []struct {
		n, total int64
		want     string
		bad      bool
	}{{0, 0, "-", false}, {0, 10, "0.0%", false}, {1, 100, "1.0%", false}, {2, 100, "2.0%", true}, {1, 100000, "<0.1%", false}} {
		if got, bad := ratePct(tc.n, tc.total), badRate(tc.n, tc.total); got != tc.want || bad != tc.bad {
			t.Errorf("%d/%d = %q %v", tc.n, tc.total, got, bad)
		}
	}
}

func TestOverview_MachineSection(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	mustContain(t, e.get(t, c, "/admin"), "<h2>Machine</h2>", "not configured", "unknown")

	now := e.clk.Now()
	const mib = 1 << 20
	e.host.info = machine.Info{
		HeapInUse: 12 * mib, Sys: 30 * mib, RSS: 45 * mib, Goroutines: 17, NumGC: 4,
		MemTotal: 1000 * mib, MemAvailable: 100 * mib, DiskTotal: 1000 * mib, DiskFree: 30 * mib,
		Backup: machine.Backup{Configured: true, File: "prod-2026-12-15.db.gz", SizeBytes: 2 * mib, FinishedAt: now.Add(-30 * time.Hour)},
	}
	mustContain(t, e.get(t, c, "/admin"), "12.0 MiB", "45.0 MiB", "10% free of 1000.0 MiB", "low memory", "3% free of",
		"almost full", "prod-2026-12-15.db.gz", "2.0 MiB", `class="pill warn">late`, "30 h ago")

	e.host.info.Backup = machine.Backup{Configured: true, Error: "No status file yet: run the backup."}
	mustContain(t, e.get(t, c, "/admin"), "No status file yet", `class="pill bad">unknown`)
}

func TestNewMeter_Thresholds(t *testing.T) {
	for _, tc := range []struct {
		free uint64
		tone string
	}{{100, "ok"}, {15, "ok"}, {14, "warn"}, {5, "warn"}, {4, "bad"}, {0, "bad"}} {
		if m := newMeter(tc.free, 100, lowDiskPct, fullDiskPct); m.Tone != tc.tone || !m.Known {
			t.Errorf("free %d: %+v", tc.free, m)
		}
	}
	if newMeter(0, 0, 15, 5).Known {
		t.Error("unknown total is known")
	}
}

func TestBackupPill_Thresholds(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		age  time.Duration
		tone string
	}{{time.Hour, "ok"}, {26 * time.Hour, "ok"}, {26*time.Hour + 1, "warn"}, {50 * time.Hour, "warn"}, {50*time.Hour + 1, "bad"}} {
		if p := backupPill(now, machine.Backup{Configured: true, FinishedAt: now.Add(-tc.age)}); p.Tone != tc.tone {
			t.Errorf("age %s: %+v", tc.age, p)
		}
	}
}

func TestUsers_ShowsCountsChartsAndTopFavourites(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	mustContain(t, e.get(t, c, "/admin/users"), "No favourites yet.", "New users per day", "0 in total")

	e.seed(t)
	now := e.clk.Now().UnixMilli()
	for _, q := range []string{
		"INSERT INTO users (id, email, display_name, created_at) VALUES ('u1', 'u1@example.com', 'n', ?1)",
		"INSERT INTO favourites (user_id, pokemon_id, added_at) VALUES ('u1', 25, ?1)",
		"INSERT INTO favourites (user_id, pokemon_id, added_at) VALUES ('u1', 1, ?1)",
		"INSERT INTO sessions (id, user_id, token_hash, created_at, last_used_at, expires_at) VALUES ('s', 'u1', x'01', ?1, ?1, ?1 + 1000)",
	} {
		if _, err := e.db.Write.ExecContext(t.Context(), q, now); err != nil {
			t.Fatal(err)
		}
	}
	body := e.get(t, c, "/admin/users")
	mustContain(t, body, "pikachu", "bulbasaur", `<dd class="value">2.0</dd>`, "Tue Dec 15: 1 new users", "Tue Dec 15: 2 new installations", "Sat Dec 5: 1 new installations")
	if strings.Contains(body, "u1@example.com") {
		t.Error("the page shows an email")
	}
}

func TestNewDailyChart_CoversThirtyUTCDaysEndingToday(t *testing.T) {
	now := time.Date(2026, 12, 22, 23, 59, 0, 0, time.UTC)
	today := now.Unix() / 86400
	c := newDailyChart(now, map[int64]int64{today: 4, today - 29: 2, today - 30: 100}, "things")
	if len(c.Bars) != 30 || c.Total != 6 || c.Peak != 4 || c.Bars[29].Pct != 100 || c.Bars[0].Pct != 50 || c.Bars[29].Label != "Dec 22" {
		t.Fatalf("%+v", c)
	}
}
