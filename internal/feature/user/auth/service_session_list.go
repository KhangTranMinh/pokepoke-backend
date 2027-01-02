package auth

// Các phiên đăng nhập của một user: xem, xoá, dọn phiên hết hạn.

import (
	"context"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

// SessionView is one entry of GET /v1/me/sessions.
type SessionView struct {
	ID         string  `json:"id"`
	DeviceName *string `json:"deviceName"`
	CreatedAt  string  `json:"createdAt"`
	LastUsedAt string  `json:"lastUsedAt"`
	Current    bool    `json:"current"`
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
		v := SessionView{ID: r.ID, CreatedAt: text.ISOMillis(r.CreatedAt), LastUsedAt: text.ISOMillis(r.LastUsedAt), Current: r.ID == p.SessionID}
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
