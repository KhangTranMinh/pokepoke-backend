package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Creds is the login form.
func Creds(user, pass string) url.Values {
	return url.Values{"username": {user}, "password": {pass}}
}

// Login signs in and returns the session cookie.
func (e *Env) Login(t *testing.T) *http.Cookie {
	t.Helper()
	rec := e.Do(http.MethodPost, "/admin/login", Creds("admin", TestPass))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login status = %d, body %s", rec.Code, rec.Body)
	}
	return SessionCookie(t, rec)
}

// Login2 logs in from a fresh IP so earlier attempts do not hit the rate limit.
func (e *Env) Login2(t *testing.T) *http.Cookie {
	t.Helper()
	return SessionCookie(t, e.Do(http.MethodPost, "/admin/login", Creds("admin", TestPass), IP("198.51.100.99")))
}

// SessionCookie is the session cookie a response set.
func SessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == admin.CookieName {
			return c
		}
	}
	t.Fatal("no session cookie in response")
	return nil
}

// CSRFInput finds the CSRF token of a page.
var CSRFInput = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

// CSRF returns the CSRF token of the session.
func (e *Env) CSRF(t *testing.T, c *http.Cookie) string {
	t.Helper()
	m := CSRFInput.FindStringSubmatch(e.Get(t, c, "/admin/release/app-versions"))
	if m == nil {
		t.Fatal("no csrf field on the app page")
	}
	return m[1]
}

// LoginAs stores a staff account of area, with TestPass, and signs in with it.
func (e *Env) LoginAs(t *testing.T, username, area string) *http.Cookie {
	t.Helper()
	ok, err := e.DB.CreateStaff(t.Context(), db.Staff{Username: username, Area: area, PasswordHash: HashOf(t, TestPass), CreatedAt: 1, CreatedBy: "admin"})
	if err != nil || !ok {
		t.Fatalf("create %s: %v %v", username, ok, err)
	}
	return SessionCookie(t, e.Do(http.MethodPost, "/admin/login", Creds(username, TestPass), IP("203.0.113."+strconv.Itoa(len(username)+len(area)))))
}
