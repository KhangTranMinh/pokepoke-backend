package auth

// Xoá tài khoản: phải đăng nhập Google lại ngay trước đó.

import (
	"context"
	"fmt"
	"time"
)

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
