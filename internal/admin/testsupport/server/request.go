package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// ReqOpt changes a request before it is sent.
type ReqOpt func(*http.Request)

// Header sets a request header.
func Header(k, v string) ReqOpt { return func(r *http.Request) { r.Header.Set(k, v) } }

// IP sets the address the request comes from.
func IP(a string) ReqOpt { return func(r *http.Request) { r.RemoteAddr = a + ":4000" } }

// Cookie adds a cookie.
func Cookie(c *http.Cookie) ReqOpt {
	return func(r *http.Request) { r.AddCookie(c) }
}

// Do sends a request to the server.
func (e *Env) Do(method, path string, form url.Values, opts ...ReqOpt) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequestWithContext(context.Background(), method, path, body)
	req.RemoteAddr = "203.0.113.5:4000"
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, o := range opts {
		o(req)
	}
	rec := httptest.NewRecorder()
	e.H.ServeHTTP(rec, req)
	return rec
}

// Get returns the body of a signed-in GET, which must answer 200.
func (e *Env) Get(t *testing.T, c *http.Cookie, path string) string {
	t.Helper()
	rec := e.Do(http.MethodGet, path, nil, Cookie(c))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, body %s", path, rec.Code, rec.Body)
	}
	return rec.Body.String()
}

// Post posts a signed-in form: status, body, Location.
func (e *Env) Post(c *http.Cookie, path string, form url.Values) (int, string, string) {
	rec := e.Do(http.MethodPost, path, form, Cookie(c))
	return rec.Code, rec.Body.String(), rec.Header().Get("Location")
}

// Send posts a signed-in form and checks the status.
func (e *Env) Send(t *testing.T, c *http.Cookie, path string, form url.Values, want int) (body, location string) {
	t.Helper()
	rec := e.Do(http.MethodPost, path, form, Cookie(c))
	if rec.Code != want {
		t.Fatal(path, form.Get("do"), rec.Code, rec.Body.String())
	}
	return rec.Body.String(), rec.Header().Get("Location")
}

// CreditPost posts key / value pairs with the CSRF token.
func (e *Env) CreditPost(c *http.Cookie, token, path string, kv ...string) (int, string, string) {
	form := url.Values{"csrf": {token}}
	for i := 0; i+1 < len(kv); i += 2 {
		form.Set(kv[i], kv[i+1])
	}
	rec := e.Do(http.MethodPost, path, form, Cookie(c))
	return rec.Code, rec.Body.String(), rec.Header().Get("Location")
}

// CSP is the Content-Security-Policy of a page.
func (e *Env) CSP(t *testing.T, c *http.Cookie, path string) string {
	t.Helper()
	return e.Do(http.MethodGet, path, nil, Cookie(c)).Header().Get("Content-Security-Policy")
}
