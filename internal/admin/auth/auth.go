// Package auth is the sign-in of /admin: one account, in-memory sessions, the
// session cookie, the login rate limit, CSRF tokens and the security headers.
// It knows no page.
package auth

// Đăng nhập bằng cookie thay cho Bearer token. Trình duyệt TỰ gửi cookie kèm mọi request, kể cả request do trang web
// khác kích hoạt, nên cần chống CSRF (sameOrigin, CSRFToken). App tự gắn header nên không gặp vấn đề này.

import (
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

const (
	// CookieName is the session cookie (Path=/admin).
	CookieName = "pp_admin"
	// SessionTTL is the absolute lifetime of a session.
	SessionTTL = 12 * time.Hour
	// LoginAttemptsPerMinute is the POST /admin/login limit per IP.
	LoginAttemptsPerMinute = 5

	loginPath = "/admin/login"
)

//go:embed login.html
var files embed.FS

// Config of the sign-in.
type Config struct {
	Username     string
	PasswordHash string // bcrypt
	Origin       string // scheme://host the pages are served from
	Secure       bool   // cookie only over https
	TrustProxy   bool
	Clock        clock.Clock
	Log          *slog.Logger
}

// Guard keeps the sessions and protects the pages (implements sharedui.Session).
type Guard struct {
	cfg      Config
	userSum  [32]byte
	sessions *sessions
	limiter  *attemptLimiter
	screen   *sharedui.Screen // of the login page, set by Parse
}

// NewGuard builds the guard.
func NewGuard(cfg Config) *Guard {
	return &Guard{
		cfg:      cfg,
		userSum:  sha256.Sum256([]byte(cfg.Username)),
		sessions: newSessions(cfg.Clock),
		limiter:  newAttemptLimiter(cfg.Clock, LoginAttemptsPerMinute, time.Minute),
	}
}

// Parse parses the login page, drawn by site. Call it before Routes.
func (g *Guard) Parse(site *sharedui.Site) error {
	screen, err := site.Screen("login", files, sharedui.Options{})
	if err != nil {
		return err
	}
	g.screen = screen
	return nil
}

// Routes adds the login and logout routes.
func (g *Guard) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+loginPath, g.Secured(g.getLoginPage))
	mux.HandleFunc("POST "+loginPath, g.Secured(g.postLogin))
	mux.HandleFunc("POST /admin/logout", g.Secured(g.postLogout))
}

// Secured adds the security headers and the same-origin check for POST.
//
// Các header này ra lệnh cho trình duyệt: không cache, không cho nhúng vào iframe, chỉ nạp tài nguyên cùng trang.
func (g *Guard) Secured(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Cache-Control", "no-store")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Content-Security-Policy", sharedui.ContentPolicy)
		hd.Set("Referrer-Policy", "same-origin")
		if r.Method == http.MethodPost && !g.sameOrigin(r) {
			g.cfg.Log.WarnContext(r.Context(), "admin: cross-origin POST rejected", "requestId", httpx.RequestIDFrom(r.Context()), "path", r.URL.Path)
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// sameOrigin is the CSRF check on top of SameSite=Strict: a present Origin
// must equal the public origin; without one, a browser-sent Sec-Fetch-Site
// must not be cross-site (plain clients such as curl send neither).
// Browsers send "Origin: null" for a same-origin form POST under some
// referrer policies (no-referrer), so a null Origin is accepted only when the
// browser-set Sec-Fetch-Site says same-origin.
func (g *Guard) sameOrigin(r *http.Request) bool {
	s := r.Header.Get("Sec-Fetch-Site")
	switch o := r.Header.Get("Origin"); o {
	case "":
	case "null":
		return s == "same-origin"
	default:
		return o == g.cfg.Origin
	}
	if s != "" {
		return s == "same-origin" || s == "none"
	}
	return true
}

// Authed redirects to the login page unless the request carries a live session.
func (g *Guard) Authed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !g.LoggedIn(r) {
			http.Redirect(w, r, loginPath, http.StatusSeeOther)
			return
		}
		next(w, r)
	}
}

// LoggedIn reports whether the request carries a live session.
func (g *Guard) LoggedIn(r *http.Request) bool {
	c, err := r.Cookie(CookieName)
	return err == nil && g.sessions.valid(c.Value)
}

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
	// Both checks always run, so a wrong username costs the same as a wrong password.
	sum := sha256.Sum256([]byte(user))
	// So sánh thời gian cố định: `==` dừng ở ký tự sai đầu tiên, kẻ tấn công đo thời gian có thể đoán dần.
	userOK := subtle.ConstantTimeCompare(sum[:], g.userSum[:]) == 1
	passOK := bcrypt.CompareHashAndPassword([]byte(g.cfg.PasswordHash), []byte(pass)) == nil
	if !userOK || !passOK {
		g.cfg.Log.WarnContext(r.Context(), "admin login failed", "requestId", rid, "ip", ip)
		p := g.page(r)
		p.Error = "Invalid username or password."
		g.screen.Render(w, r, http.StatusUnauthorized, p)
		return
	}
	token, err := g.sessions.create()
	if err != nil {
		g.cfg.Log.ErrorContext(r.Context(), "admin: create session failed", "requestId", rid, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	g.cfg.Log.InfoContext(r.Context(), "admin login ok", "requestId", rid, "ip", ip)
	http.SetCookie(w, g.cookie(token, int(SessionTTL.Seconds())))
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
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
