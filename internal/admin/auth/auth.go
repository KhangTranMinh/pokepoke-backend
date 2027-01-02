// Package auth is the sign-in of /admin: the account of the environment file and
// the staff accounts, what each may open, in-memory sessions, the login rate
// limit, CSRF tokens and the security headers. It draws no
// page: the form is pages/login.
package auth

// File này: cấu hình. login.go: đăng nhập; access.go: quyền theo khu; session.go: phiên; csrf.go, headers.go,
// ratelimit.go: bảo vệ; staff_accounts.go: tài khoản nhân viên.

import (
	"crypto/sha256"
	"log/slog"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
)

const (
	// CookieName is the session cookie (Path=/admin).
	CookieName = "pp_admin"
	// SessionTTL is the absolute lifetime of a session.
	SessionTTL = 12 * time.Hour
	// LoginAttemptsPerMinute is the POST /admin/login limit per IP.
	LoginAttemptsPerMinute = 5
)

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
