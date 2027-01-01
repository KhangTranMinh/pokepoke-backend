// Package staff is the page on which the admin account manages the others.
package staff

import (
	"context"
	"embed"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

//go:embed *.html
var files embed.FS

// Accounts manages the accounts (implemented by *auth.StaffAccounts).
type Accounts interface {
	List(ctx context.Context) ([]db.StaffRow, error)
	Create(ctx context.Context, username, area, password, actor string) error
	SetPassword(ctx context.Context, username, password, actor string) error
	Delete(ctx context.Context, username, actor string) error
}

// Sessions ends the sessions of an account (implemented by *auth.Guard).
type Sessions interface{ SignOut(username string) }

// Page is the Staff page.
type Page struct {
	*sharedui.Screen
	accounts Accounts
	sessions Sessions
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, accounts Accounts, sessions Sessions) (*Page, error) {
	screen, err := site.Screen("staff", files, sharedui.Options{})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, accounts: accounts, sessions: sessions}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathStaff, h.getPage)
	handle("POST "+menu.PathStaff, h.postAdd)
	handle("GET "+menu.PathStaff+"/edit", h.getEditPage)
	handle("POST "+menu.PathStaff+"/password", h.postPassword)
	handle("POST "+menu.PathStaff+"/delete", h.postDelete)
}

// row is one account of the list.
type row struct {
	Username, Area, CreatedBy string
	CreatedAt                 time.Time
}

type staffData struct {
	CSRF, Notice string
	Problem      string // of the form that was sent
	Username     string // typed into the add form
	Area         string
	Areas        []menu.Area
	Rows         []row
	Edit         *row // the account to change, nil = the list
	Min, Max     int  // bounds of a password
}

var notices = map[string]string{
	"added":    "Account created. Give the person the username and password yourself; the password can not be shown again.",
	"password": "Password changed. The account has to sign in again.",
	"deleted":  "Account deleted and signed out.",
}

func (h *Page) render(w http.ResponseWriter, r *http.Request, status int, d staffData) {
	d.CSRF, d.Areas, d.Min, d.Max = h.SessionCSRF(r), menu.Areas(), auth.MinPassword, auth.MaxPassword
	h.Render(w, r, status, h.View(r, "staff", d))
}

func (h *Page) failed(w http.ResponseWriter, r *http.Request, err error) {
	h.Log.ErrorContext(r.Context(), "admin: staff failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
}

// rows lists the accounts; false = it has answered.
func (h *Page) rows(w http.ResponseWriter, r *http.Request) ([]row, bool) {
	list, err := h.accounts.List(r.Context())
	if err != nil {
		h.failed(w, r, err)
		return nil, false
	}
	titles := map[string]string{}
	for _, a := range menu.Areas() {
		titles[a.Dir()] = a.Title
	}
	out := make([]row, len(list))
	for i, s := range list {
		out[i] = row{Username: s.Username, Area: titles[s.Area], CreatedBy: s.CreatedBy, CreatedAt: time.UnixMilli(s.CreatedAt)}
		if out[i].Area == "" {
			out[i].Area = s.Area + " (no longer exists)"
		}
	}
	return out, true
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	if rows, ok := h.rows(w, r); ok {
		h.render(w, r, http.StatusOK, staffData{Rows: rows, Notice: notices[r.URL.Query().Get("done")]})
	}
}

func (h *Page) postAdd(w http.ResponseWriter, r *http.Request) {
	if !h.CSRFForm(w, r) {
		return
	}
	d := staffData{Username: auth.StaffUsername(r.PostFormValue("username")), Area: r.PostFormValue("area")}
	err := h.accounts.Create(r.Context(), d.Username, d.Area, r.PostFormValue("password"), h.Actor(r.Context()))
	if err == nil {
		h.done(w, r, "added")
		return
	}
	if d.Problem = problem(err); d.Problem == "" {
		h.failed(w, r, err)
		return
	}
	if rows, ok := h.rows(w, r); ok {
		d.Rows = rows
		h.render(w, r, http.StatusBadRequest, d)
	}
}

func (h *Page) getEditPage(w http.ResponseWriter, r *http.Request) {
	h.renderEdit(w, r, http.StatusOK, r.URL.Query().Get("user"), "")
}

func (h *Page) renderEdit(w http.ResponseWriter, r *http.Request, status int, username, problem string) {
	rows, ok := h.rows(w, r)
	if !ok {
		return
	}
	for _, one := range rows {
		if one.Username == username {
			h.render(w, r, status, staffData{Edit: &one, Problem: problem})
			return
		}
	}
	h.render(w, r, http.StatusNotFound, staffData{Rows: rows, Problem: auth.ErrUnknown.Error()})
}

func (h *Page) postPassword(w http.ResponseWriter, r *http.Request) {
	h.change(w, r, "password", func(username string) error {
		return h.accounts.SetPassword(r.Context(), username, r.PostFormValue("password"), h.Actor(r.Context()))
	})
}

func (h *Page) postDelete(w http.ResponseWriter, r *http.Request) {
	h.change(w, r, "deleted", func(username string) error {
		return h.accounts.Delete(r.Context(), username, h.Actor(r.Context()))
	})
}

// change applies a change to the account of the form, and signs it out.
func (h *Page) change(w http.ResponseWriter, r *http.Request, done string, apply func(username string) error) {
	if !h.CSRFForm(w, r) {
		return
	}
	username := r.PostFormValue("username")
	if err := apply(username); err != nil {
		if p := problem(err); p != "" {
			h.renderEdit(w, r, http.StatusBadRequest, username, p)
			return
		}
		h.failed(w, r, err)
		return
	}
	h.sessions.SignOut(username)
	h.done(w, r, done)
}

func (h *Page) done(w http.ResponseWriter, r *http.Request, what string) {
	http.Redirect(w, r, menu.PathStaff+"?"+url.Values{"done": {table.OneOf(what, "added", "password", "deleted")}}.Encode(), http.StatusSeeOther)
}

// problem is what the person can fix, "" for a failure of the server.
func problem(err error) string {
	for _, known := range []error{auth.ErrUsername, auth.ErrTaken, auth.ErrArea, auth.ErrPassword, auth.ErrUnknown} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return ""
}
