package db

// Bảng users, user_identities (tài khoản Google liên kết) và sessions (mỗi lần đăng nhập trên một máy = một dòng).
// Token gốc không bao giờ vào DB, chỉ có hash SHA-256: lộ file DB cũng không đăng nhập được.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// User is a row of users plus what the API exposes about it.
type User struct {
	ID              string
	Email           string
	EmailVerified   bool
	HasPassword     bool
	DisplayName     string
	CreatedAt       int64    // epoch millis
	LinkedProviders []string // e.g. ["google"]
	Demo            bool     // made by the demo data button of local / dev; can never sign in
}

// NewUser holds the columns written when a user is created.
type NewUser struct {
	ID            string
	Email         string // already trimmed + lowercased
	EmailVerified bool
	DisplayName   string
	CreatedAt     int64
}

// SessionInfo is one session as listed to its owner.
type SessionInfo struct {
	ID         string
	DeviceName string
	CreatedAt  int64
	LastUsedAt int64
	ExpiresAt  int64
}

// SessionRecord is a session found by refresh token hash.
type SessionRecord struct {
	SessionInfo
	UserID    string
	TokenHash []byte // hash of the current refresh token
	RotatedAt int64  // epoch millis of the last rotation; 0 = never rotated
}

// Rotation replaces the refresh token of a session.
type Rotation struct {
	ID          string
	CurrentHash []byte // the rotation only happens if this is still the current hash
	NewHash     []byte
	Now         int64
	ExpiresAt   int64
}

// NewSession holds the columns written when a session is created.
type NewSession struct {
	ID         string
	UserID     string
	TokenHash  []byte
	DeviceName string
	Now        int64
	ExpiresAt  int64
}

// Identity is a linked external account.
type Identity struct {
	Provider, Subject, UserID, Email string
	CreatedAt                        int64
}

// Cột NULL đọc ra kiểu sql.NullInt64 / NullString (= Long? / String? của Kotlin): Valid = false nghĩa là NULL.
func toUser(r sqlc.User, providers []string) User {
	return User{
		ID: r.ID, Email: r.Email, EmailVerified: r.EmailVerifiedAt.Valid,
		HasPassword: r.PasswordHash.Valid, DisplayName: r.DisplayName, CreatedAt: r.CreatedAt, Demo: r.Demo != 0,
		LinkedProviders: providers,
	}
}

// CreateUser inserts a user without a password. A duplicate email is an error.
func (d *DB) CreateUser(ctx context.Context, u NewUser) error {
	verified := sql.NullInt64{}
	if u.EmailVerified {
		verified = sql.NullInt64{Int64: u.CreatedAt, Valid: true}
	}
	if err := d.WriteQ.InsertUser(ctx, sqlc.InsertUserParams{
		ID: u.ID, Email: u.Email, EmailVerifiedAt: verified, DisplayName: u.DisplayName, CreatedAt: u.CreatedAt,
	}); err != nil {
		return fmt.Errorf("insert user: %w", err)
	}
	return nil
}

// GetUser returns the user with its linked providers; ok is false if unknown.
func (d *DB) GetUser(ctx context.Context, id string) (u User, ok bool, err error) {
	row, err := d.ReadQ.GetUser(ctx, id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return User{}, false, nil
	case err != nil:
		return User{}, false, fmt.Errorf("get user: %w", err)
	}
	providers, err := d.ReadQ.ListIdentityProviders(ctx, id)
	if err != nil {
		return User{}, false, fmt.Errorf("list identities: %w", err)
	}
	if providers == nil {
		providers = []string{}
	}
	return toUser(row, providers), true, nil
}

// GetUserByEmail finds a user by (case-insensitive) email.
func (d *DB) GetUserByEmail(ctx context.Context, email string) (u User, ok bool, err error) {
	row, err := d.ReadQ.GetUserByEmail(ctx, email)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return User{}, false, nil
	case err != nil:
		return User{}, false, fmt.Errorf("get user by email: %w", err)
	}
	return toUser(row, nil), true, nil
}

// UpdateDisplayName sets the display name; false if the user does not exist.
func (d *DB) UpdateDisplayName(ctx context.Context, id, name string) (bool, error) {
	n, err := d.WriteQ.UpdateDisplayName(ctx, sqlc.UpdateDisplayNameParams{DisplayName: name, ID: id})
	if err != nil {
		return false, fmt.Errorf("update display name: %w", err)
	}
	return n > 0, nil
}

// DeleteUser deletes the user; sessions, identities (and, from B10,
// favourites) go with it through ON DELETE CASCADE.
func (d *DB) DeleteUser(ctx context.Context, id string) (bool, error) {
	n, err := d.WriteQ.DeleteUser(ctx, id)
	if err != nil {
		return false, fmt.Errorf("delete user: %w", err)
	}
	return n > 0, nil
}

// CreateSession inserts a session. then runs in the same transaction (e.g. to
// record the sign-in); if it fails, no session is stored.
func (d *DB) CreateSession(ctx context.Context, s NewSession, then ...TxFunc) error {
	dev := sql.NullString{String: s.DeviceName, Valid: s.DeviceName != ""}
	return d.InTx(ctx, func(tx *sql.Tx) error {
		if err := d.WriteQ.WithTx(tx).InsertSession(ctx, sqlc.InsertSessionParams{
			ID: s.ID, UserID: s.UserID, TokenHash: s.TokenHash, DeviceName: dev,
			CreatedAt: s.Now, LastUsedAt: s.Now, ExpiresAt: s.ExpiresAt,
		}); err != nil {
			return fmt.Errorf("insert session: %w", err)
		}
		return runAll(tx, then)
	})
}

func runAll(tx *sql.Tx, fns []TxFunc) error {
	for _, fn := range fns {
		if err := fn(tx); err != nil {
			return err
		}
	}
	return nil
}

// SessionByTokenHash finds a session (expired or not) by SHA-256 of its
// current refresh token.
func (d *DB) SessionByTokenHash(ctx context.Context, hash []byte) (s SessionRecord, ok bool, err error) {
	r, err := d.ReadQ.GetSessionByHash(ctx, hash)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return SessionRecord{}, false, nil
	case err != nil:
		return SessionRecord{}, false, fmt.Errorf("get session: %w", err)
	}
	return SessionRecord{
		UserID: r.UserID, TokenHash: r.TokenHash, RotatedAt: r.RotatedAt.Int64,
		SessionInfo: SessionInfo{ID: r.ID, DeviceName: r.DeviceName.String, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt, ExpiresAt: r.ExpiresAt},
	}, true, nil
}

// SessionByPrevTokenHash finds a session by SHA-256 of the refresh token it had
// just before its last rotation.
func (d *DB) SessionByPrevTokenHash(ctx context.Context, hash []byte) (s SessionRecord, ok bool, err error) {
	r, err := d.ReadQ.GetSessionByPrevHash(ctx, hash)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return SessionRecord{}, false, nil
	case err != nil:
		return SessionRecord{}, false, fmt.Errorf("get session by previous token: %w", err)
	}
	return SessionRecord{
		UserID: r.UserID, TokenHash: r.TokenHash, RotatedAt: r.RotatedAt.Int64,
		SessionInfo: SessionInfo{ID: r.ID, DeviceName: r.DeviceName.String, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt, ExpiresAt: r.ExpiresAt},
	}, true, nil
}

// RotateSession stores the new refresh token hash, keeps the old one as the
// previous hash and slides the expiry. false: CurrentHash is no longer current
// (another rotation won, or the session is gone).
func (d *DB) RotateSession(ctx context.Context, r Rotation) (bool, error) {
	n, err := d.WriteQ.RotateSession(ctx, sqlc.RotateSessionParams{
		NewHash: r.NewHash, RotatedAt: sql.NullInt64{Int64: r.Now, Valid: true}, LastUsedAt: r.Now,
		ExpiresAt: r.ExpiresAt, ID: r.ID, CurrentHash: r.CurrentHash,
	})
	if err != nil {
		return false, fmt.Errorf("rotate session: %w", err)
	}
	return n > 0, nil
}

// DeleteSessionByRefreshHash removes the session whose current or previous
// refresh token has this hash (no error if none).
func (d *DB) DeleteSessionByRefreshHash(ctx context.Context, hash []byte) error {
	if err := d.WriteQ.DeleteSessionByRefreshHash(ctx, hash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteUserSession removes session id only if it belongs to userID.
func (d *DB) DeleteUserSession(ctx context.Context, userID, id string) (bool, error) {
	n, err := d.WriteQ.DeleteUserSession(ctx, sqlc.DeleteUserSessionParams{ID: id, UserID: userID})
	if err != nil {
		return false, fmt.Errorf("delete user session: %w", err)
	}
	return n > 0, nil
}

// ListSessions returns the sessions of a user, most recently used first.
func (d *DB) ListSessions(ctx context.Context, userID string) ([]SessionInfo, error) {
	rows, err := d.ReadQ.ListUserSessions(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	out := make([]SessionInfo, len(rows))
	for i, r := range rows {
		out[i] = SessionInfo{ID: r.ID, DeviceName: r.DeviceName.String, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt, ExpiresAt: r.ExpiresAt}
	}
	return out, nil
}

// DeleteExpiredSessions removes sessions that expired at or before now and
// returns how many.
func (d *DB) DeleteExpiredSessions(ctx context.Context, now int64) (int64, error) {
	n, err := d.WriteQ.DeleteExpiredSessions(ctx, now)
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return n, nil
}

// GetIdentity finds a linked external account; ok is false if none.
func (d *DB) GetIdentity(ctx context.Context, provider, subject string) (id Identity, ok bool, err error) {
	r, err := d.ReadQ.GetIdentity(ctx, sqlc.GetIdentityParams{Provider: provider, Subject: subject})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Identity{}, false, nil
	case err != nil:
		return Identity{}, false, fmt.Errorf("get identity: %w", err)
	}
	return Identity{Provider: r.Provider, Subject: r.Subject, UserID: r.UserID, Email: r.Email, CreatedAt: r.CreatedAt}, true, nil
}

// CreateUserWithIdentity creates a user and its external identity in ONE
// transaction, so a user never exists half-linked. then runs in the same
// transaction (e.g. to record the registration); if it fails, nothing is stored.
func (d *DB) CreateUserWithIdentity(ctx context.Context, u NewUser, ident Identity, then ...TxFunc) error {
	verified := sql.NullInt64{}
	if u.EmailVerified {
		verified = sql.NullInt64{Int64: u.CreatedAt, Valid: true}
	}
	return d.InTx(ctx, func(tx *sql.Tx) error {
		q := d.WriteQ.WithTx(tx)
		if err := q.InsertUser(ctx, sqlc.InsertUserParams{ID: u.ID, Email: u.Email, EmailVerifiedAt: verified, DisplayName: u.DisplayName, CreatedAt: u.CreatedAt}); err != nil {
			return fmt.Errorf("insert user: %w", err)
		}
		if err := q.InsertIdentity(ctx, sqlc.InsertIdentityParams{Provider: ident.Provider, Subject: ident.Subject, UserID: u.ID, Email: ident.Email, CreatedAt: ident.CreatedAt}); err != nil {
			return fmt.Errorf("insert identity: %w", err)
		}
		return runAll(tx, then)
	})
}
