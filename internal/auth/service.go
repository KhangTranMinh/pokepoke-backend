// Package auth implements sessions and the signed-in user's account
// (docs/plan.md §7.1): bearer tokens stored as SHA-256, sliding expiry,
// /v1/me, session management and the expired-session cleanup job. Google
// login (B09) creates users and sessions through this service.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/db"
)

// Session lifetime (plan.md §7.1).
const (
	// SessionTTL is the idle lifetime: every use extends the expiry to now + SessionTTL.
	SessionTTL = 60 * 24 * time.Hour
	// TouchInterval caps how often a session row is written (at most once per interval).
	TouchInterval = time.Hour

	tokenBytes     = 32
	maxTokenLen    = 128 // anything longer cannot be one of our tokens
	maxDisplayName = 50
	timeLayout     = "2006-01-02T15:04:05Z"
)

// Errors mapped to api.md §7 codes by the handler.
var (
	ErrUnauthorized       = errors.New("auth: unauthorized")
	ErrInvalidDisplayName = errors.New("auth: invalid display name")
	ErrNotFound           = errors.New("auth: not found")
)

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	CreateUser(ctx context.Context, u db.NewUser) error
	GetUser(ctx context.Context, id string) (db.User, bool, error)
	UpdateDisplayName(ctx context.Context, id, name string) (bool, error)
	DeleteUser(ctx context.Context, id string) (bool, error)
	CreateSession(ctx context.Context, s db.NewSession) error
	SessionByTokenHash(ctx context.Context, hash []byte) (db.SessionRecord, bool, error)
	TouchSession(ctx context.Context, id string, lastUsed, expires int64) error
	DeleteSessionByTokenHash(ctx context.Context, hash []byte) error
	DeleteUserSession(ctx context.Context, userID, id string) (bool, error)
	ListSessions(ctx context.Context, userID string) ([]db.SessionInfo, error)
	DeleteExpiredSessions(ctx context.Context, now int64) (int64, error)
}

// Principal is the authenticated caller, put in the request context.
type Principal struct {
	UserID    string
	SessionID string
}

// Session is a freshly created session; Token is shown to the client once.
type Session struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"-"`
}

// UserView is the User model of api.md §2.
type UserView struct {
	ID              string   `json:"id"`
	Email           string   `json:"email"`
	EmailVerified   bool     `json:"emailVerified"`
	DisplayName     string   `json:"displayName"`
	HasPassword     bool     `json:"hasPassword"`
	LinkedProviders []string `json:"linkedProviders"`
	TwoFactor       bool     `json:"twoFactorEnabled"`
	CreatedAt       string   `json:"createdAt"`
}

// SessionView is one entry of GET /v1/me/sessions.
type SessionView struct {
	ID         string  `json:"id"`
	DeviceName *string `json:"deviceName"`
	CreatedAt  string  `json:"createdAt"`
	LastUsedAt string  `json:"lastUsedAt"`
	Current    bool    `json:"current"`
}

// Service implements the session and account use cases.
type Service struct {
	store Store
	clock clock.Clock
	log   *slog.Logger

	google GoogleVerifier // nil: Google sign-in not configured
	gstore GoogleStore
}

// NewService builds the service.
func NewService(store Store, clk clock.Clock, log *slog.Logger) *Service {
	return &Service{store: store, clock: clk, log: log}
}

// HashToken is the stored form of a session token.
func HashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// NewSession creates a session for userID and returns its token (random 32
// bytes, base64url). Only the token's SHA-256 is stored.
func (s *Service) NewSession(ctx context.Context, userID, deviceName string) (Session, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return Session{}, fmt.Errorf("generate token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	id, err := uuid.NewV7()
	if err != nil {
		return Session{}, fmt.Errorf("generate session id: %w", err)
	}
	now := s.clock.Now()
	expires := now.Add(SessionTTL)
	if err := s.store.CreateSession(ctx, db.NewSession{
		ID: id.String(), UserID: userID, TokenHash: HashToken(token),
		DeviceName: truncate(strings.TrimSpace(deviceName), 100), Now: now.UnixMilli(), ExpiresAt: expires.UnixMilli(),
	}); err != nil {
		return Session{}, err
	}
	return Session{Token: token, ExpiresAt: expires}, nil
}

// Authenticate resolves a bearer token. Unknown or expired -> ErrUnauthorized.
// A valid use slides the expiry forward, written at most once per TouchInterval.
func (s *Service) Authenticate(ctx context.Context, token string) (Principal, error) {
	if token == "" || len(token) > maxTokenLen {
		return Principal{}, ErrUnauthorized
	}
	rec, ok, err := s.store.SessionByTokenHash(ctx, HashToken(token))
	if err != nil {
		return Principal{}, err
	}
	now := s.clock.Now()
	if !ok || now.UnixMilli() >= rec.ExpiresAt {
		return Principal{}, ErrUnauthorized
	}
	if now.Sub(time.UnixMilli(rec.LastUsedAt)) >= TouchInterval {
		if err := s.store.TouchSession(ctx, rec.ID, now.UnixMilli(), now.Add(SessionTTL).UnixMilli()); err != nil {
			// The session itself is valid; failing to extend it must not log the user out.
			s.log.WarnContext(ctx, "touch session failed", "error", err)
		}
	}
	return Principal{UserID: rec.UserID, SessionID: rec.ID}, nil
}

// Logout deletes the session of token. An unknown token is not an error.
func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" || len(token) > maxTokenLen {
		return nil
	}
	return s.store.DeleteSessionByTokenHash(ctx, HashToken(token))
}

// Me returns the user of the principal.
func (s *Service) Me(ctx context.Context, userID string) (UserView, error) {
	u, ok, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return UserView{}, err
	}
	if !ok {
		return UserView{}, ErrUnauthorized // the user was deleted under a live token
	}
	return userView(u), nil
}

// UpdateDisplayName validates (trim, 1..50 characters) and stores the name.
func (s *Service) UpdateDisplayName(ctx context.Context, userID, name string) (UserView, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > maxDisplayName {
		return UserView{}, ErrInvalidDisplayName
	}
	ok, err := s.store.UpdateDisplayName(ctx, userID, name)
	if err != nil {
		return UserView{}, err
	}
	if !ok {
		return UserView{}, ErrUnauthorized
	}
	return s.Me(ctx, userID)
}

// Sessions lists the principal's sessions, marking the current one.
func (s *Service) Sessions(ctx context.Context, p Principal) ([]SessionView, error) {
	rows, err := s.store.ListSessions(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	out := make([]SessionView, len(rows))
	for i, r := range rows {
		v := SessionView{ID: r.ID, CreatedAt: formatTime(r.CreatedAt), LastUsedAt: formatTime(r.LastUsedAt), Current: r.ID == p.SessionID}
		if r.DeviceName != "" {
			name := r.DeviceName
			v.DeviceName = &name
		}
		out[i] = v
	}
	return out, nil
}

// DeleteSession removes one of the principal's own sessions (the current one
// too: that is a logout). Someone else's or an unknown id -> ErrNotFound.
func (s *Service) DeleteSession(ctx context.Context, p Principal, id string) error {
	ok, err := s.store.DeleteUserSession(ctx, p.UserID, id)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// CleanupExpired deletes expired sessions and returns how many.
func (s *Service) CleanupExpired(ctx context.Context) (int64, error) {
	return s.store.DeleteExpiredSessions(ctx, s.clock.Now().UnixMilli())
}

func userView(u db.User) UserView {
	providers := u.LinkedProviders
	if providers == nil {
		providers = []string{}
	}
	return UserView{
		ID: u.ID, Email: u.Email, EmailVerified: u.EmailVerified, DisplayName: u.DisplayName,
		HasPassword: u.HasPassword, LinkedProviders: providers, TwoFactor: false, CreatedAt: formatTime(u.CreatedAt),
	}
}

func formatTime(millis int64) string { return time.UnixMilli(millis).UTC().Format(timeLayout) }

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
