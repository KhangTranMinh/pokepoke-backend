package auth

// Ai đang đăng nhập và được mở trang nào.

import (
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Authed redirects to the login page unless the request carries a live session,
// and refuses an account that may not open the route at path.
func (g *Guard) Authed(path string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		who, ok := g.identity(r)
		if !ok {
			http.Redirect(w, r, menu.PathLogin, http.StatusSeeOther)
			return
		}
		if !who.MayOpen(path) {
			g.cfg.Log.WarnContext(r.Context(), "admin: area refused", "requestId", httpx.RequestIDFrom(r.Context()), "username", who.Username, "path", path)
			http.Error(w, "your account can not open this page", http.StatusForbidden)
			return
		}
		next(w, r.WithContext(sharedui.WithIdentity(r.Context(), who)))
	}
}

func (g *Guard) identity(r *http.Request) (sharedui.Identity, bool) {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return sharedui.Identity{}, false
	}
	return g.sessions.find(c.Value)
}

// LoggedIn reports whether the request carries a live session.
func (g *Guard) LoggedIn(r *http.Request) bool {
	_, ok := g.identity(r)
	return ok
}

// SignOut ends every session of an account.
func (g *Guard) SignOut(username string) { g.sessions.deleteOf(username) }
