package push

// FCM token của từng tài khoản (api.md §21.4). Token là bí mật: không log, không hiện ở /admin. Xóa phiên đăng
// nhập (đăng xuất, thu hồi, refresh bị dùng lại, hết hạn, xóa tài khoản) thì DB tự xóa token theo (cascade).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Bounds of a registration.
const (
	maxTokenLen       = 4096
	maxTokensPerUser  = 10 // the oldest go first
	tokenCharFirst    = '!'
	tokenCharLast     = '~'
	platformOfDevices = "android"
)

// ErrNoSession means the session of the access token is gone or expired.
var ErrNoSession = errors.New("push: session is gone")

// TokenStore is what the registry needs from the database.
type TokenStore interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
}

// Registration is one token of one installation.
type Registration struct {
	UserID, SessionID, InstallationID, Token string
}

// Tokens keeps the device tokens.
type Tokens struct {
	store TokenStore
	clk   clock.Clock
}

// NewTokens builds the registry.
func NewTokens(store TokenStore, clk clock.Clock) *Tokens { return &Tokens{store: store, clk: clk} }

func validToken(t string) bool {
	if t == "" || len(t) > maxTokenLen {
		return false
	}
	for i := range len(t) {
		if t[i] < tokenCharFirst || t[i] > tokenCharLast {
			return false
		}
	}
	return true
}

// Register stores the token of an installation for the signed-in account. The
// installation and the token leave whoever had them.
func (s *Tokens) Register(ctx context.Context, r Registration) error {
	now := s.clk.Now().UnixMilli()
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		q := sqlc.New(tx)
		n, err := q.LiveSession(ctx, sqlc.LiveSessionParams{ID: r.SessionID, UserID: r.UserID, Now: now})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoSession
		}
		if err := q.DropTokenElsewhere(ctx, sqlc.DropTokenElsewhereParams{Token: r.Token, InstallationID: r.InstallationID}); err != nil {
			return err
		}
		if err := q.UpsertDeviceToken(ctx, sqlc.UpsertDeviceTokenParams{InstallationID: r.InstallationID, UserID: r.UserID,
			SessionID: r.SessionID, Token: r.Token, At: now}); err != nil {
			return err
		}
		return q.TrimDeviceTokens(ctx, sqlc.TrimDeviceTokensParams{UserID: r.UserID, Keep: maxTokensPerUser})
	})
	if err != nil {
		return fmt.Errorf("register push token: %w", err)
	}
	return nil
}

// Unregister removes the token of an installation, if it is the account's.
func (s *Tokens) Unregister(ctx context.Context, userID, installationID string) error {
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		return sqlc.New(tx).DeleteDeviceToken(ctx, sqlc.DeleteDeviceTokenParams{InstallationID: installationID, UserID: userID})
	})
	if err != nil {
		return fmt.Errorf("remove push token: %w", err)
	}
	return nil
}
