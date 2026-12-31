// Package auth implements sessions and the signed-in user's account
// (docs/design.md §7.1): short-lived JWT access tokens, rotating refresh tokens
// stored as SHA-256, /v1/me, session management and the expired-session cleanup
// job. Google login (B09) creates users and sessions through this service.
package auth

// Đăng nhập, nhìn từ phía server. Luồng đầy đủ:
//   1. App lấy Google ID token (Credential Manager) -> POST /v1/auth/google         [google_service.go]
//   2. Server kiểm token với Google, tìm hoặc tạo user, tạo session                  [google.go, session.go]
//   3. Trả về cặp token: access token (15 phút) + refresh token (60 ngày)            [token.go, session.go]
//   4. App gửi "Authorization: Bearer <access>"; middleware Require kiểm chữ ký      [middleware.go]
//   5. Nhận 401 token_expired -> POST /v1/auth/refresh lấy cặp mới (Authenticator của OkHttp)
// Vì sao hai token: access token kiểm bằng phép tính, không đọc DB, nên nhanh nhưng không thu hồi ngay được;
// do đó cho sống ngắn. Refresh token nằm trong DB nên thu hồi được, và chỉ dùng ở refresh / logout.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const (
	maxDisplayName = 50
	timeLayout     = "2006-01-02T15:04:05Z"
)

// Errors mapped to api.md §7 codes by the handler.
var (
	ErrUnauthorized = errors.New("auth: unauthorized")
	// ErrTokenExpired is an ErrUnauthorized whose access token can be refreshed.
	ErrTokenExpired       = fmt.Errorf("%w: access token expired", ErrUnauthorized)
	ErrInvalidDisplayName = errors.New("auth: invalid display name")
	ErrNotFound           = errors.New("auth: not found")
)

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	CreateUser(ctx context.Context, u db.NewUser) error
	GetUser(ctx context.Context, id string) (db.User, bool, error)
	UpdateDisplayName(ctx context.Context, id, name string) (bool, error)
	DeleteUser(ctx context.Context, id string) (bool, error)
	CreateSession(ctx context.Context, s db.NewSession, then ...db.TxFunc) error
	SessionByTokenHash(ctx context.Context, hash []byte) (db.SessionRecord, bool, error)
	SessionByPrevTokenHash(ctx context.Context, hash []byte) (db.SessionRecord, bool, error)
	RotateSession(ctx context.Context, r db.Rotation) (bool, error)
	DeleteSessionByRefreshHash(ctx context.Context, hash []byte) error
	DeleteUserSession(ctx context.Context, userID, id string) (bool, error)
	ListSessions(ctx context.Context, userID string) ([]db.SessionInfo, error)
	DeleteExpiredSessions(ctx context.Context, now int64) (int64, error)
}

// Principal is the authenticated caller, put in the request context.
//
// "Ai đang gọi". Lấy từ access token, handler đọc bằng PrincipalFrom(ctx). Không bao giờ lấy user id từ body / URL,
// vì client có thể gửi id của người khác.
type Principal struct {
	UserID    string
	SessionID string
}

// UserView is the User model of api.md §2.
//
// UserView là hình dạng JSON trả cho app; db.User là hình dạng trong DB. Tách ra để đổi DB không làm đổi API
// và để không lỡ trả ra trường nhạy cảm.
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

// ActivityLog records the account events of api.md §15.4 in the transaction of
// the change they describe (implemented by *events.Service). Which app
// installation and usage session asked is in ctx (httpx.WithClient). It must use
// only tx: see db.InTx.
//
// Khai báo ở đây (không import package events) vì events cần auth cho Bearer: import ngược lại sẽ thành vòng.
type ActivityLog interface {
	UserRegistered(ctx context.Context, tx *sql.Tx, userID string) error
	LoggedIn(ctx context.Context, tx *sql.Tx, userID string) error
}

// EnableActivityLog records registrations and sign-ins in l.
func (s *Service) EnableActivityLog(l ActivityLog) { s.activity = l }

// inSameTx turns an ActivityLog method into what the store runs in its
// transaction; nothing when there is no log.
func (s *Service) inSameTx(ctx context.Context, userID string, record func(ActivityLog, context.Context, *sql.Tx, string) error) []db.TxFunc {
	if s.activity == nil {
		return nil
	}
	return []db.TxFunc{func(tx *sql.Tx) error { return record(s.activity, ctx, tx, userID) }}
}

// Service implements the session and account use cases.
type Service struct {
	store  Store
	tokens TokenIssuer
	clock  clock.Clock
	log    *slog.Logger

	google GoogleVerifier // nil: Google sign-in not configured
	gstore GoogleStore

	activity ActivityLog // nil: sign-ins are not recorded
}

// NewService builds the service.
func NewService(store Store, tokens TokenIssuer, clk clock.Clock, log *slog.Logger) *Service {
	return &Service{store: store, tokens: tokens, clock: clk, log: log}
}

// requireUser is ErrUnauthorized if the user of a still-valid access token has
// been deleted.
//
// Access token vẫn đúng chữ ký tới 15 phút sau khi tài khoản bị xóa, nên chỗ cần user thật phải hỏi lại DB.
func (s *Service) requireUser(ctx context.Context, userID string) error {
	_, ok, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrUnauthorized
	}
	return nil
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
	if len(rows) == 0 {
		if err := s.requireUser(ctx, p.UserID); err != nil {
			return nil, err
		}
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
		if err := s.requireUser(ctx, p.UserID); err != nil {
			return err
		}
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
