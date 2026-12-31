package auth

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const (
	providerGoogle = "google"
	// ReauthMaxAge is how old a re-authentication ID token may be (design.md §7.6a).
	ReauthMaxAge = 5 * time.Minute
	// reauthSkew tolerates a Google clock slightly ahead of ours.
	reauthSkew = time.Minute
)

// LoginResult is the LoginResult model of api.md §2 (Phase 1: always authenticated).
type LoginResult struct {
	Status  string   `json:"status"`
	Session Session  `json:"session"`
	User    UserView `json:"user"`
}

// GoogleStore is the extra persistence Google login needs (implemented by *db.DB).
type GoogleStore interface {
	GetIdentity(ctx context.Context, provider, subject string) (db.Identity, bool, error)
	GetUserByEmail(ctx context.Context, email string) (db.User, bool, error)
	CreateUserWithIdentity(ctx context.Context, u db.NewUser, ident db.Identity, then ...db.TxFunc) error
}

// EnableGoogle turns on Google sign-in with the given verifier.
func (s *Service) EnableGoogle(v GoogleVerifier, store GoogleStore) {
	s.google, s.gstore = v, store
}

// LoginWithGoogle implements design.md §7.3 for Phase 1: the Google identity
// logs in its user; an unknown identity creates a new verified user without
// password (display name = Google name); an email already owned by a user
// without this identity is ErrAccountConflict (never linked automatically).
func (s *Service) LoginWithGoogle(ctx context.Context, idToken, deviceName string) (LoginResult, error) {
	if s.google == nil {
		return LoginResult{}, ErrNotConfigured
	}
	claims, err := s.google.Verify(ctx, idToken)
	if err != nil {
		return LoginResult{}, err
	}
	userID, err := s.googleUserID(ctx, claims)
	if err != nil {
		return LoginResult{}, err
	}
	sess, err := s.NewSession(ctx, userID, deviceName)
	if err != nil {
		return LoginResult{}, err
	}
	u, err := s.Me(ctx, userID)
	if err != nil {
		return LoginResult{}, err
	}
	return LoginResult{Status: "authenticated", Session: sess, User: u}, nil
}

// Định danh bằng `sub` của Google chứ không bằng email, vì email của một tài khoản có thể đổi.
// Ba nhánh: đã liên kết -> user đó; email đã thuộc user khác -> 409; còn lại -> tạo user mới.
func (s *Service) googleUserID(ctx context.Context, c GoogleClaims) (string, error) {
	ident, ok, err := s.gstore.GetIdentity(ctx, providerGoogle, c.Subject)
	if err != nil {
		return "", err
	}
	if ok {
		return ident.UserID, nil
	}
	email := strings.ToLower(strings.TrimSpace(c.Email))
	if _, exists, err := s.gstore.GetUserByEmail(ctx, email); err != nil {
		return "", err
	} else if exists {
		// A concurrent first login of this same account may have just created
		// the user: look the identity up again before calling it a conflict.
		if ident, ok, err := s.gstore.GetIdentity(ctx, providerGoogle, c.Subject); err != nil {
			return "", err
		} else if ok {
			return ident.UserID, nil
		}
		s.log.WarnContext(ctx, "google login: email belongs to a user without this identity", "provider", providerGoogle)
		return "", ErrAccountConflict
	}
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("generate user id: %w", err)
	}
	now := s.clock.Now().UnixMilli()
	name := strings.TrimSpace(c.Name)
	if name == "" {
		name, _, _ = strings.Cut(email, "@")
	}
	// Hai request đăng nhập lần đầu cùng lúc: cả hai thấy "chưa có", một bên tạo trước, bên kia lỗi UNIQUE.
	// Bên thua tìm lại identity thay vì trả lỗi. App ít gặp kiểu race này, server thì phải tính tới.
	err = s.gstore.CreateUserWithIdentity(ctx,
		db.NewUser{ID: id.String(), Email: email, EmailVerified: true, DisplayName: truncate(name, maxDisplayName), CreatedAt: now},
		db.Identity{Provider: providerGoogle, Subject: c.Subject, Email: email, CreatedAt: now},
		s.inSameTx(ctx, id.String(), ActivityLog.UserRegistered)...)
	if err != nil {
		// A concurrent first login of the same account may have won the race.
		if ident, ok, gerr := s.gstore.GetIdentity(ctx, providerGoogle, c.Subject); gerr == nil && ok {
			return ident.UserID, nil
		}
		return "", err
	}
	return id.String(), nil
}

// DeleteAccount deletes the principal's user (sessions, identities and, later,
// favourites cascade) after a reauth with a FRESH Google ID token of one of
// the user's own Google identities (design.md §7.6a).
func (s *Service) DeleteAccount(ctx context.Context, p Principal, googleIDToken string) error {
	if s.google == nil {
		return ErrNotConfigured
	}
	// A deleted user with a still-valid access token is 401, not a failed reauth.
	if err := s.requireUser(ctx, p.UserID); err != nil {
		return err
	}
	if googleIDToken == "" {
		return ErrReauthFailed
	}
	claims, err := s.google.Verify(ctx, googleIDToken)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrReauthFailed, err)
	}
	age := s.clock.Now().Sub(claims.IssuedAt)
	if age > ReauthMaxAge || age < -reauthSkew {
		return fmt.Errorf("%w: token issued %s ago", ErrReauthFailed, age.Round(time.Second))
	}
	ident, ok, err := s.gstore.GetIdentity(ctx, providerGoogle, claims.Subject)
	if err != nil {
		return err
	}
	if !ok || ident.UserID != p.UserID {
		return fmt.Errorf("%w: identity does not belong to this user", ErrReauthFailed)
	}
	deleted, err := s.store.DeleteUser(ctx, p.UserID)
	if err != nil {
		return err
	}
	if !deleted {
		return ErrUnauthorized
	}
	return nil
}
