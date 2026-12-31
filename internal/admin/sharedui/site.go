// Package sharedui draws the pages of /admin: the layout, the static files and the
// Screen every page has. What pages put on it is in the folders below: menu,
// table, form, widget, format. None of them knows a page.
package sharedui

// Mỗi trang là một Screen: bộ template riêng (layout chung + *.html của trang) và các việc trang nào cũng làm.

import (
	"embed"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
)

// ContentPolicy is the Content-Security-Policy of every page; pages showing
// images of another origin add an img-src to it.
const ContentPolicy = "default-src 'self'; style-src 'self' 'unsafe-inline'"

//go:embed templates/*.html static/style.css static/admin.js
var assets embed.FS

// Session is what a page needs to know about the sign-in (implemented by
// *auth.Guard).
type Session interface {
	LoggedIn(r *http.Request) bool
	// CSRF is the token of the forms of this session.
	CSRF(r *http.Request) string
	// CheckForm parses a posted form and checks its token; false = it has
	// answered.
	CheckForm(w http.ResponseWriter, r *http.Request) bool
}

// Handle registers a signed-in page route.
type Handle func(pattern string, h http.HandlerFunc)

// Config is what every page gets.
type Config struct {
	Env      string
	Version  string
	Username string // the actor of writes
	Clock    clock.Clock
	Log      *slog.Logger
	Session  Session
}

// Site makes the screens of the pages.
type Site struct {
	Config
	base *template.Template
}

// NewSite parses the layout.
func NewSite(cfg Config) (*Site, error) {
	base, err := template.New("").Funcs(funcs()).ParseFS(assets, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse admin layout: %w", err)
	}
	return &Site{Config: cfg, base: base}, nil
}

// Static serves an embedded file of the layout.
func Static(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		b, err := assets.ReadFile(name)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", contentType)
		// Pages link these files with ?v=<build version>, so a deploy changes the URL.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		_, _ = w.Write(b) // a failed write means the client went away
	}
}
