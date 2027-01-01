// Package auth is the sign-in of /admin: the account of the environment file and
// the staff accounts, what each may open, in-memory sessions, the login rate
// limit, CSRF tokens and the security headers. The only page it knows is the
// sign-in form.
package auth

// File này: cấu hình và route. login.go: đăng nhập; access.go: quyền theo khu; session.go: phiên; csrf.go, headers.go,
// ratelimit.go: bảo vệ; staff_accounts.go: tài khoản nhân viên.

import (
	"crypto/sha256"
	"embed"
	"log/slog"
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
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
	Staff        *StaffAccounts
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
