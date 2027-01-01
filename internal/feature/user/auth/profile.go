package auth

// Hồ sơ của user đang đăng nhập: /v1/me.

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

const (
	maxDisplayName = 50
)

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

func userView(u db.User) UserView {
	providers := u.LinkedProviders
	if providers == nil {
		providers = []string{}
	}
	return UserView{
		ID: u.ID, Email: u.Email, EmailVerified: u.EmailVerified, DisplayName: u.DisplayName,
		HasPassword: u.HasPassword, LinkedProviders: providers, TwoFactor: false, CreatedAt: text.ISOMillis(u.CreatedAt),
	}
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
