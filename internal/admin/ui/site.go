// Package ui is what the pages of /admin share: the layout and static files, the
// menu, formatting, pills, the confirmation dialog and the form helpers. It
// knows no page.
package ui

// Mỗi trang là một Screen: bộ template riêng (layout chung + *.html của trang) và các việc trang nào cũng làm.

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// ContentPolicy is the Content-Security-Policy of every page; pages showing
// images of another origin add an img-src to it.
const ContentPolicy = "default-src 'self'; style-src 'self' 'unsafe-inline'"

//go:embed layout.html chart.html changes.html static/style.css static/admin.js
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
	base, err := template.New("").Funcs(funcs()).ParseFS(assets, "layout.html", "chart.html", "changes.html")
	if err != nil {
		return nil, fmt.Errorf("parse admin layout: %w", err)
	}
	return &Site{Config: cfg, base: base}, nil
}

// Screen is one page: its templates and what every page does.
type Screen struct {
	*Site
	name string
	tmpl *template.Template
}

// Options of one screen.
type Options struct {
	Columns map[string][]Column // the tables of the page, by id
	Funcs   template.FuncMap    // template functions only this page uses
}

// Screen parses every *.html of files on top of a copy of the layout.
func (s *Site) Screen(name string, files fs.FS, o Options) (*Screen, error) {
	c, err := s.base.Clone()
	if err != nil {
		return nil, fmt.Errorf("clone admin layout: %w", err)
	}
	own := maps.Clone(o.Funcs)
	if own == nil {
		own = template.FuncMap{}
	}
	columns := o.Columns
	own["cols"] = func(table string) []Column { return columns[table] }
	if c, err = c.Funcs(own).ParseFS(files, "*.html"); err != nil {
		return nil, fmt.Errorf("parse admin page %s: %w", name, err)
	}
	return &Screen{Site: s, name: name, tmpl: c}, nil
}

// Data is what every template gets; the page's own data is in Data.
type Data struct {
	Title    string
	Active   string // nav item
	Env      string
	Version  string
	LoggedIn bool
	Refresh  bool      // auto-refresh every 30 s
	Error    string    // banner
	Now      time.Time // from the injected Clock; base of relative times
	Data     any
}

// View is the Data of a page whose menu entry is active.
func (s *Screen) View(r *http.Request, active string, data any) Data {
	return Data{Active: active, Env: s.Env, Version: s.Version, LoggedIn: s.Session.LoggedIn(r), Now: s.Clock.Now(), Data: data}
}

// Render writes the page.
//
// Dựng ra bộ nhớ trước rồi mới gửi: template lỗi giữa chừng thì vẫn trả được 500 thay vì nửa trang HTML.
func (s *Screen) Render(w http.ResponseWriter, r *http.Request, status int, d Data) {
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, "layout", d); err != nil {
		s.Log.ErrorContext(r.Context(), "admin: render failed", "requestId", httpx.RequestIDFrom(r.Context()), "page", s.name, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes()) // a failed write means the client went away
}

// LoadErr records a data-loading failure: logged, and shown as a banner
// without the raw error (the log page has it).
func (s *Screen) LoadErr(r *http.Request, what string, err error, errs *[]string) {
	s.Log.ErrorContext(r.Context(), "admin: load failed", "requestId", httpx.RequestIDFrom(r.Context()), "what", what, "error", err)
	*errs = append(*errs, what)
}

// WithErrors puts the banner of the failed loads on d.
func (s *Screen) WithErrors(d Data, errs []string) Data {
	if len(errs) > 0 {
		d.Error = "Could not load: " + strings.Join(errs, ", ") + " (see the log page)."
	}
	return d
}

// SessionCSRF is the form token of the request's session.
func (s *Screen) SessionCSRF(r *http.Request) string { return s.Session.CSRF(r) }

// CSRFForm parses and checks a posted form; false = it has answered.
func (s *Screen) CSRFForm(w http.ResponseWriter, r *http.Request) bool {
	return s.Session.CheckForm(w, r)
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
