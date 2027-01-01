package tests_test

import (
	"net/http"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestStaticFiles_HeadersAndTheUnchangedPolicy(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	for path, contentType := range map[string]string{
		"/admin/static/admin.js": "text/javascript; charset=utf-8", "/admin/static/style.css": "text/css; charset=utf-8",
	} {
		rec := e.Do(http.MethodGet, path+"?v=abc1234", nil)
		h := rec.Header()
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 || h.Get("Content-Type") != contentType ||
			h.Get("Cache-Control") != "public, max-age=31536000, immutable" || h.Get("Content-Security-Policy") != server.WantCSP ||
			h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: %d %v", path, rec.Code, h)
		}
	}
	// Pages that show no images keep the plain policy.
	for _, path := range []string{"/admin", "/admin/release/flags", "/admin/money/credit", "/admin/monitor/logs", "/admin/release/app-versions"} {
		if got := e.Do(http.MethodGet, path, nil, server.Cookie(c)).Header().Get("Content-Security-Policy"); got != server.WantCSP {
			t.Errorf("%s: %q", path, got)
		}
	}
}

func TestStylesheet_IsCacheableAndLinkedByVersion(t *testing.T) {
	e := server.NewEnv(t, func(c *admin.Config) { c.Version = "abc 1&2" })
	c := e.Login(t)

	css := e.Do(http.MethodGet, "/admin/static/style.css?v=abc", nil)
	if got, want := css.Header().Get("Cache-Control"), "public, max-age=31536000, immutable"; css.Code != http.StatusOK || got != want {
		t.Fatalf("status %d, Cache-Control = %q, want %q", css.Code, got, want)
	}
	if css.Header().Get("X-Content-Type-Options") != "nosniff" || css.Header().Get("Content-Security-Policy") == "" {
		t.Errorf("security headers missing on the stylesheet: %v", css.Header())
	}
	for _, p := range []string{"/admin", "/admin/operations/devices", "/admin/monitor/push", "/admin/monitor/logs"} {
		rec := e.Do(http.MethodGet, p, nil, server.Cookie(c))
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q, want no-store", p, got)
		}
		server.MustContain(t, rec.Body.String(), `href="/admin/static/style.css?v=abc%201%262"`)
	}
	login := e.Do(http.MethodGet, "/admin/login", nil)
	if got := login.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("login: Cache-Control = %q, want no-store", got)
	}
	server.MustContain(t, login.Body.String(), `/admin/static/style.css?v=`)
}
