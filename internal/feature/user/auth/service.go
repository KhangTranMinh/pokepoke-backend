// Package auth implements sessions and the signed-in user's account
// (docs/design.md §7.1): short-lived JWT access tokens, rotating refresh tokens
// stored as SHA-256, /v1/me, session management and the expired-session cleanup
// job. Google login (B09) creates users and sessions through this service.
package auth

// Đăng nhập, nhìn từ phía server. Luồng đầy đủ:
//   1. App lấy Google ID token (Credential Manager) -> POST /v1/auth/google         [service_google.go]
//   2. Server kiểm token với Google, tìm hoặc tạo user, tạo session                  [google.go, service_session.go]
//   3. Trả về cặp token: access token (15 phút) + refresh token (60 ngày)            [token.go, service_session.go]
//   4. App gửi "Authorization: Bearer <access>"; middleware Require kiểm chữ ký      [http_middleware.go]
//   5. Nhận 401 token_expired -> POST /v1/auth/refresh lấy cặp mới (Authenticator của OkHttp)
// Vì sao hai token: access token kiểm bằng phép tính, không đọc DB, nên nhanh nhưng không thu hồi ngay được;
// do đó cho sống ngắn. Refresh token nằm trong DB nên thu hồi được, và chỉ dùng ở refresh / logout.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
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
