package auth_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestUnauthenticated_PagesRedirectToLogin(t *testing.T) {
	e := server.NewEnv(t)
	for _, p := range []string{"/admin", "/admin/", "/admin/operations/devices", "/admin/operations/users", "/admin/monitor/push", "/admin/monitor/traffic", "/admin/monitor/logs", "/admin/monitor/logs?id=1"} {
		rec := e.Do(http.MethodGet, p, nil)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
			t.Errorf("GET %s = %d -> %q, want 303 -> /admin/login", p, rec.Code, rec.Header().Get("Location"))
		}
	}
}

func TestUnknownCookieAndGarbageCookieAreNotLoggedIn(t *testing.T) {
	e := server.NewEnv(t)
	for _, v := range []string{"", "nope", strings.Repeat("a", 43)} {
		rec := e.Do(http.MethodGet, "/admin", nil, server.Cookie(&http.Cookie{Name: admin.CookieName, Value: v}))
		if rec.Code != http.StatusSeeOther {
			t.Errorf("cookie %q: status %d, want 303", v, rec.Code)
		}
	}
}

func TestUnknownAdminPathIs404(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	if rec := e.Do(http.MethodGet, "/admin/nope", nil, server.Cookie(c)); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestLoginForm_RendersWithSecurityHeaders(t *testing.T) {
	e := server.NewEnv(t)
	rec := e.Do(http.MethodGet, "/admin/login", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	server.MustContain(t, rec.Body.String(), `name="username"`, `name="password"`, `action="/admin/login"`)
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
	e := server.NewEnv(t)
	c := e.Login(t)
	for _, p := range []string{"/admin", "/admin/operations/devices", "/admin/monitor/push", "/admin/monitor/logs", "/admin/static/style.css", "/admin/static/admin.js"} {
		rec := e.Do(http.MethodGet, p, nil, server.Cookie(c))
		for _, k := range []string{"Cache-Control", "X-Frame-Options", "Content-Security-Policy", "Referrer-Policy"} {
			if rec.Header().Get(k) == "" {
				t.Errorf("%s: missing %s", p, k)
			}
		}
	}
}

func TestStyleSheetIsServedWithoutLogin(t *testing.T) {
	e := server.NewEnv(t)
	rec := e.Do(http.MethodGet, "/admin/static/style.css", nil)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") || rec.Body.Len() == 0 {
		t.Fatalf("css: %d %q len %d", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
}

func TestLogin_WrongUsernameAndWrongPasswordGiveTheSameAnswer(t *testing.T) {
	e := server.NewEnv(t)
	a := e.Do(http.MethodPost, "/admin/login", server.Creds("root", server.TestPass), server.IP("198.51.100.1"))
	b := e.Do(http.MethodPost, "/admin/login", server.Creds("admin", "wrong"), server.IP("198.51.100.2"))
	if a.Code != http.StatusUnauthorized || b.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d / %d, want 401", a.Code, b.Code)
	}
	if a.Body.String() != b.Body.String() {
		t.Fatal("wrong username and wrong password are distinguishable")
	}
	server.MustContain(t, a.Body.String(), "Invalid username or password")
	for _, rec := range []*httptest.ResponseRecorder{a, b} {
		if len(rec.Result().Cookies()) != 0 {
			t.Fatal("a failed login set a cookie")
		}
	}
}

func TestLogin_SuccessSetsASecureHttpOnlyStrictCookieForTwelveHours(t *testing.T) {
	e := server.NewEnv(t)
	rec := e.Do(http.MethodPost, "/admin/login", server.Creds("admin", server.TestPass))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin" {
		t.Fatalf("login = %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
	c := server.SessionCookie(t, rec)
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/admin" || c.MaxAge != 12*3600 {
		t.Fatalf("cookie = %+v", c)
	}
	if len(c.Value) != 43 { // 32 random bytes, base64url without padding
		t.Fatalf("token length = %d, want 43", len(c.Value))
	}
	if body := e.Get(t, c, "/admin"); !strings.Contains(body, "Overview") {
		t.Fatal("overview not shown after login")
	}
}

func TestLogin_CookieIsNotSecureOverPlainHTTPBaseURL(t *testing.T) {
	e := server.NewEnv(t, func(c *admin.Config) { c.BaseURL = "http://127.0.0.1:8080" })
	rec := e.Do(http.MethodPost, "/admin/login", server.Creds("admin", server.TestPass), server.Header("Origin", "http://127.0.0.1:8080"))
	if c := server.SessionCookie(t, rec); c.Secure {
		t.Fatal("cookie is Secure although the base URL is http")
	}
}

func TestLogin_EveryLoginGetsAFreshToken(t *testing.T) {
	e := server.NewEnv(t)
	a := server.SessionCookie(t, e.Do(http.MethodPost, "/admin/login", server.Creds("admin", server.TestPass), server.IP("198.51.100.1")))
	b := server.SessionCookie(t, e.Do(http.MethodPost, "/admin/login", server.Creds("admin", server.TestPass), server.IP("198.51.100.2")))
	if a.Value == b.Value {
		t.Fatal("two logins share a token")
	}
}

func TestLogin_CustomUsernameIsHonoured(t *testing.T) {
	e := server.NewEnv(t, func(c *admin.Config) { c.Username = "boss" })
	if rec := e.Do(http.MethodPost, "/admin/login", server.Creds("admin", server.TestPass)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("default username accepted: %d", rec.Code)
	}
	if rec := e.Do(http.MethodPost, "/admin/login", server.Creds("boss", server.TestPass), server.IP("198.51.100.9")); rec.Code != http.StatusSeeOther {
		t.Fatalf("configured username rejected: %d", rec.Code)
	}
}

func TestLogin_FormWhileLoggedInRedirectsToOverview(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	rec := e.Do(http.MethodGet, "/admin/login", nil, server.Cookie(c))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin" {
		t.Fatalf("status = %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestLogin_SessionExpiresAfterTwelveHours(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	e.Clk.Advance(12*time.Hour - time.Second)
	e.Get(t, c, "/admin")
	e.Clk.Advance(2 * time.Second)
	if rec := e.Do(http.MethodGet, "/admin", nil, server.Cookie(c)); rec.Code != http.StatusSeeOther {
		t.Fatalf("status after 12h = %d, want 303", rec.Code)
	}
}

func TestLogout_EndsTheSessionAndClearsTheCookie(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	rec := e.Do(http.MethodPost, "/admin/logout", url.Values{}, server.Cookie(c))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
		t.Fatalf("logout = %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
	if cleared := server.SessionCookie(t, rec); cleared.MaxAge >= 0 || cleared.Value != "" {
		t.Fatalf("cookie not cleared: %+v", cleared)
	}
	if rec := e.Do(http.MethodGet, "/admin", nil, server.Cookie(c)); rec.Code != http.StatusSeeOther {
		t.Fatalf("old cookie still works: %d", rec.Code)
	}
}

func TestLogout_GETIsNotAllowed(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	if rec := e.Do(http.MethodGet, "/admin/logout", nil, server.Cookie(c)); rec.Code == http.StatusOK || rec.Code == http.StatusSeeOther {
		t.Fatalf("GET /admin/logout = %d", rec.Code)
	}
	e.Get(t, c, "/admin") // still logged in
}

func TestLogin_SixWrongPasswordsInARowGet429(t *testing.T) {
	e := server.NewEnv(t)
	for i := 1; i <= 5; i++ {
		if rec := e.Do(http.MethodPost, "/admin/login", server.Creds("admin", "wrong")); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i, rec.Code)
		}
	}
	rec := e.Do(http.MethodPost, "/admin/login", server.Creds("admin", "wrong"))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("attempt 6 = %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	// Even the right password is refused while limited.
	if rec := e.Do(http.MethodPost, "/admin/login", server.Creds("admin", server.TestPass)); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("correct password while limited = %d, want 429", rec.Code)
	}
	// Another IP is not affected; the same IP recovers after the window.
	if rec := e.Do(http.MethodPost, "/admin/login", server.Creds("admin", server.TestPass), server.IP("198.51.100.77")); rec.Code != http.StatusSeeOther {
		t.Fatalf("other IP = %d, want 303", rec.Code)
	}
	e.Clk.Advance(time.Minute + time.Second)
	if rec := e.Do(http.MethodPost, "/admin/login", server.Creds("admin", server.TestPass)); rec.Code != http.StatusSeeOther {
		t.Fatalf("after a minute = %d, want 303", rec.Code)
	}
}

func TestLogin_RateLimitUsesForwardedIPOnlyWhenTheProxyIsTrusted(t *testing.T) {
	e := server.NewEnv(t, func(c *admin.Config) { c.TrustProxy = true })
	for i := 0; i < 6; i++ {
		e.Do(http.MethodPost, "/admin/login", server.Creds("admin", "wrong"), server.IP("127.0.0.1"), server.Header("X-Forwarded-For", "198.51.100.1"))
	}
	if rec := e.Do(http.MethodPost, "/admin/login", server.Creds("admin", "wrong"), server.IP("127.0.0.1"), server.Header("X-Forwarded-For", "198.51.100.1")); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("same forwarded IP = %d, want 429", rec.Code)
	}
	if rec := e.Do(http.MethodPost, "/admin/login", server.Creds("admin", "wrong"), server.IP("127.0.0.1"), server.Header("X-Forwarded-For", "198.51.100.2")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("other forwarded IP = %d, want 401", rec.Code)
	}
}

func TestPOST_ForeignOriginIs403(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	tests := []struct {
		name, path string
		opts       []server.ReqOpt
	}{
		{"login with a foreign Origin", "/admin/login", []server.ReqOpt{server.Header("Origin", "https://evil.example")}},
		{"login with Origin null", "/admin/login", []server.ReqOpt{server.Header("Origin", "null")}},
		{"login with Origin null from a cross-site fetch", "/admin/login", []server.ReqOpt{server.Header("Origin", "null"), server.Header("Sec-Fetch-Site", "cross-site")}},
		{"login with Origin null from a same-site (sibling) fetch", "/admin/login", []server.ReqOpt{server.Header("Origin", "null"), server.Header("Sec-Fetch-Site", "same-site")}},
		{"login with a cross-site fetch", "/admin/login", []server.ReqOpt{server.Header("Sec-Fetch-Site", "cross-site")}},
		{"login with a same-site (sibling) fetch", "/admin/login", []server.ReqOpt{server.Header("Sec-Fetch-Site", "same-site")}},
		{"logout with a foreign Origin", "/admin/logout", []server.ReqOpt{server.Header("Origin", "http://pokepoke-dev.duckdns.org"), server.Cookie(c)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.Do(http.MethodPost, tt.path, server.Creds("admin", server.TestPass), tt.opts...)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
			if len(rec.Result().Cookies()) != 0 {
				t.Fatal("a rejected POST set a cookie")
			}
		})
	}
	e.Get(t, c, "/admin") // the rejected logout did not end the session
}

func TestPOST_MatchingOriginIsAccepted(t *testing.T) {
	e := server.NewEnv(t)
	rec := e.Do(http.MethodPost, "/admin/login", server.Creds("admin", server.TestPass), server.Header("Origin", server.BaseURL), server.Header("Sec-Fetch-Site", "same-origin"))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
}

// A browser posting the login form under a no-referrer policy sends
// "Origin: null"; the browser-set Sec-Fetch-Site still proves it is same-origin.
func TestPOST_NullOriginFromSameOriginFetchIsAccepted(t *testing.T) {
	e := server.NewEnv(t)
	rec := e.Do(http.MethodPost, "/admin/login", server.Creds("admin", server.TestPass), server.Header("Origin", "null"), server.Header("Sec-Fetch-Site", "same-origin"))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
}
