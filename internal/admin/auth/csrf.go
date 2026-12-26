package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

const (
	maxFormBytes = 8 << 10
	csrfField    = "csrf"
)

// CSRFToken is bound to the session: HMAC keyed by the session token, which
// another site can neither read (HttpOnly) nor guess.
func CSRFToken(session string) string {
	mac := hmac.New(sha256.New, []byte(session))
	mac.Write([]byte("pokepoke-admin-csrf"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// CSRF is the token of the forms of the request's session.
func (g *Guard) CSRF(r *http.Request) string {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return "" // unreachable behind Authed
	}
	return CSRFToken(c.Value)
}

// CheckForm parses a submitted form (size-limited) and checks its CSRF token.
// false = it has answered already.
func (g *Guard) CheckForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return false
	}
	want := g.CSRF(r)
	if want == "" || !hmac.Equal([]byte(r.PostFormValue(csrfField)), []byte(want)) {
		g.cfg.Log.WarnContext(r.Context(), "admin: bad CSRF token", "requestId", httpx.RequestIDFrom(r.Context()), "path", r.URL.Path)
		http.Error(w, "forbidden: reload the page and try again", http.StatusForbidden)
		return false
	}
	return true
}
