package auth

// Đăng nhập và đăng xuất: so mật khẩu, mở và đóng phiên, cookie. Form nằm ở pages/login.

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strconv"

	"golang.org/x/crypto/bcrypt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// ErrCredentials is a wrong username or password; it does not say which.
var ErrCredentials = errors.New("wrong username or password")

// AllowAttempt counts a sign-in attempt of this IP. It answers 429 and returns
// false when there were too many.
func (g *Guard) AllowAttempt(w http.ResponseWriter, r *http.Request) bool {
	ip := httpx.ClientIP(r, g.cfg.TrustProxy)
	wait, ok := g.limiter.allow(ip)
	if !ok {
		g.cfg.Log.WarnContext(r.Context(), "admin login rate limited", "requestId", httpx.RequestIDFrom(r.Context()), "ip", ip)
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(wait.Seconds()+0.999))))
		http.Error(w, "too many login attempts, try again in a minute", http.StatusTooManyRequests)
	}
	return ok
}

// SignIn opens a session and sets its cookie. It logs what happened, never what
// was typed.
func (g *Guard) SignIn(w http.ResponseWriter, r *http.Request, username, password string) error {
	ip := httpx.ClientIP(r, g.cfg.TrustProxy)
	rid := httpx.RequestIDFrom(r.Context())
	who, ok, err := g.check(r.Context(), username, password)
	if err != nil {
		g.cfg.Log.ErrorContext(r.Context(), "admin: read account failed", "requestId", rid, "error", err)
		return err
	}
	if !ok {
		g.cfg.Log.WarnContext(r.Context(), "admin login failed", "requestId", rid, "ip", ip)
		return ErrCredentials
	}
	token, err := g.sessions.create(who)
	if err != nil {
		g.cfg.Log.ErrorContext(r.Context(), "admin: create session failed", "requestId", rid, "error", err)
		return err
	}
	g.cfg.Log.InfoContext(r.Context(), "admin login ok", "requestId", rid, "ip", ip, "username", who.Username)
	http.SetCookie(w, g.cookie(token, int(SessionTTL.Seconds())))
	return nil
}

// EndSession ends the session of this request and clears its cookie.
func (g *Guard) EndSession(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(CookieName); err == nil {
		g.sessions.delete(c.Value)
	}
	http.SetCookie(w, g.cookie("", -1))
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

func (g *Guard) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // Secure follows the base URL scheme on purpose: plain http only for local development
		Name: CookieName, Value: value, Path: "/admin", MaxAge: maxAge,
		HttpOnly: true, Secure: g.cfg.Secure, SameSite: http.SameSiteStrictMode,
	}
}
