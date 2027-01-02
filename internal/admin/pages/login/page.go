// Package login is the sign-in form of /admin, the one page open to everybody.
// Package auth decides who gets in.
package login

import (
	"embed"
	"errors"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
)

//go:embed *.html
var files embed.FS

// Guard opens and ends the sessions (implemented by *auth.Guard).
type Guard interface {
	LoggedIn(r *http.Request) bool
	AllowAttempt(w http.ResponseWriter, r *http.Request) bool
	SignIn(w http.ResponseWriter, r *http.Request, username, password string) error
	EndSession(w http.ResponseWriter, r *http.Request)
}

// Page is the sign-in form.
type Page struct {
	screen *sharedui.Screen
	guard  Guard
}

// NewPage parses the page.
func NewPage(site *sharedui.Site, guard Guard) (*Page, error) {
	screen, err := site.Screen("login", files, sharedui.Options{})
	if err != nil {
		return nil, err
	}
	return &Page{screen: screen, guard: guard}, nil
}

// Routes adds the login and logout routes.
func (p *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathLogin, p.getPage)
	handle("POST "+menu.PathLogin, p.postLogin)
	handle("POST "+menu.PathLogout, p.postLogout)
}

func (p *Page) getPage(w http.ResponseWriter, r *http.Request) {
	if p.guard.LoggedIn(r) {
		http.Redirect(w, r, menu.PathHome, http.StatusSeeOther)
		return
	}
	p.screen.Render(w, r, http.StatusOK, p.screen.View(r, "", nil))
}

func (p *Page) postLogin(w http.ResponseWriter, r *http.Request) {
	if !p.guard.AllowAttempt(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	err := p.guard.SignIn(w, r, r.PostFormValue("username"), r.PostFormValue("password"))
	switch {
	case errors.Is(err, auth.ErrCredentials):
		view := p.screen.View(r, "", nil)
		view.Error = "Invalid username or password."
		p.screen.Render(w, r, http.StatusUnauthorized, view)
	case err != nil: // logged by the guard
		http.Error(w, "internal error", http.StatusInternalServerError)
	default:
		http.Redirect(w, r, menu.PathHome, http.StatusSeeOther)
	}
}

func (p *Page) postLogout(w http.ResponseWriter, r *http.Request) {
	p.guard.EndSession(w, r)
	http.Redirect(w, r, menu.PathLogin, http.StatusSeeOther)
}
