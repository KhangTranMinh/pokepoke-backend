package auth

// Đăng nhập và đăng xuất: form, so mật khẩu, cookie.

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strconv"

	"golang.org/x/crypto/bcrypt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

func (g *Guard) page(r *http.Request) sharedui.Data { return g.screen.View(r, "", nil) }

func (g *Guard) getLoginPage(w http.ResponseWriter, r *http.Request) {
	if g.LoggedIn(r) {
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return
	}
	g.screen.Render(w, r, http.StatusOK, g.page(r))
}

func (g *Guard) postLogin(w http.ResponseWriter, r *http.Request) {
	ip := httpx.ClientIP(r, g.cfg.TrustProxy)
	rid := httpx.RequestIDFrom(r.Context())
	if wait, ok := g.limiter.allow(ip); !ok {
		g.cfg.Log.WarnContext(r.Context(), "admin login rate limited", "requestId", rid, "ip", ip)
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(wait.Seconds()+0.999))))
		http.Error(w, "too many login attempts, try again in a minute", http.StatusTooManyRequests)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	user, pass := r.PostFormValue("username"), r.PostFormValue("password")
	who, ok, err := g.check(r.Context(), user, pass)
	if err != nil {
		g.cfg.Log.ErrorContext(r.Context(), "admin: read account failed", "requestId", rid, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !ok {
		g.cfg.Log.WarnContext(r.Context(), "admin login failed", "requestId", rid, "ip", ip)
		p := g.page(r)
		p.Error = "Invalid username or password."
		g.screen.Render(w, r, http.StatusUnauthorized, p)
		return
	}
	token, err := g.sessions.create(who)
	if err != nil {
		g.cfg.Log.ErrorContext(r.Context(), "admin: create session failed", "requestId", rid, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	g.cfg.Log.InfoContext(r.Context(), "admin login ok", "requestId", rid, "ip", ip, "username", who.Username)
	http.SetCookie(w, g.cookie(token, int(SessionTTL.Seconds())))
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

// check returns whose username and password these are. One bcrypt comparison
// always runs, so an unknown username costs the same as a wrong password.
func (g *Guard) check(ctx context.Context, user, pass string) (sharedui.Identity, bool, error) {
	who, known, hash := sharedui.Identity{Username: g.cfg.Username, Full: true}, true, g.cfg.PasswordHash
	sum := sha256.Sum256([]byte(user))
	// So sánh thời gian cố định: `==` dừng ở ký tự sai đầu tiên, kẻ tấn công đo thời gian có thể đoán dần.
	if subtle.ConstantTimeCompare(sum[:], g.userSum[:]) != 1 {
		account, found, err := g.cfg.Staff.Find(ctx, user)
		if err != nil {
			return sharedui.Identity{}, false, err
		}
		who, known = sharedui.Identity{Username: account.Username, Area: account.Area}, found
		if found {
			hash = account.PasswordHash
		}
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(pass)) != nil || !known {
		return sharedui.Identity{}, false, nil
	}
	return who, true, nil
}

func (g *Guard) postLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(CookieName); err == nil {
		g.sessions.delete(c.Value)
	}
	http.SetCookie(w, g.cookie("", -1))
	http.Redirect(w, r, loginPath, http.StatusSeeOther)
}

func (g *Guard) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // Secure follows the base URL scheme on purpose: plain http only for local development
		Name: CookieName, Value: value, Path: "/admin", MaxAge: maxAge,
		HttpOnly: true, Secure: g.cfg.Secure, SameSite: http.SameSiteStrictMode,
	}
}
