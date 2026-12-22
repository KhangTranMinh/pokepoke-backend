package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/db"
)

// Refresh token lifetime (plan.md §7.1).
const (
	// SessionTTL is the idle lifetime of a refresh token: every refresh extends
	// the session to now + SessionTTL.
	SessionTTL = 60 * 24 * time.Hour
	// RefreshReuseWindow is how long after a rotation the previous refresh token
	// is still accepted (the client may have lost the response).
	RefreshReuseWindow = 60 * time.Second

	refreshTokenBytes  = 32
	maxRefreshTokenLen = 128 // anything longer cannot be one of our tokens
	rotateAttempts     = 3
)

// Session is the Session model of api.md §2: the token pair of one sign-in.
type Session struct {
	AccessToken           string `json:"accessToken"`
	AccessTokenExpiresAt  string `json:"accessTokenExpiresAt"`
	RefreshToken          string `json:"refreshToken"`
	RefreshTokenExpiresAt string `json:"refreshTokenExpiresAt"`
}

// HashToken is the stored form of a refresh token.
func HashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

func newRefreshToken() (string, error) {
	raw := make([]byte, refreshTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate refresh token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// tokenPair signs an access token and puts it next to the refresh token.
func (s *Service) tokenPair(userID, sessionID, refresh string, refreshExpires time.Time) (Session, error) {
	access, accessExpires, err := s.tokens.Issue(userID, sessionID)
	if err != nil {
		return Session{}, err
	}
	return Session{
		AccessToken: access, AccessTokenExpiresAt: formatTime(accessExpires.UnixMilli()),
		RefreshToken: refresh, RefreshTokenExpiresAt: formatTime(refreshExpires.UnixMilli()),
	}, nil
}

// NewSession creates a session for userID and returns its token pair. Only the
// SHA-256 of the refresh token is stored.
func (s *Service) NewSession(ctx context.Context, userID, deviceName string) (Session, error) {
	refresh, err := newRefreshToken()
	if err != nil {
		return Session{}, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Session{}, fmt.Errorf("generate session id: %w", err)
	}
	now := s.clock.Now()
	expires := now.Add(SessionTTL)
	pair, err := s.tokenPair(userID, id.String(), refresh, expires)
	if err != nil {
		return Session{}, err
	}
	if err := s.store.CreateSession(ctx, db.NewSession{
		ID: id.String(), UserID: userID, TokenHash: HashToken(refresh),
		DeviceName: truncate(strings.TrimSpace(deviceName), 100), Now: now.UnixMilli(), ExpiresAt: expires.UnixMilli(),
	}); err != nil {
		return Session{}, err
	}
	return pair, nil
}

// Authenticate verifies an access token. It never reads the database, so a
// revoked session stays usable until its access token expires (plan.md §7.1).
func (s *Service) Authenticate(_ context.Context, token string) (Principal, error) {
	return s.tokens.Verify(token)
}

// Refresh rotates the refresh token and returns a new pair. The previous token
// is accepted for RefreshReuseWindow after the rotation; presented later it is
// taken as stolen and the whole session is deleted. Every refusal is
// ErrUnauthorized.
func (s *Service) Refresh(ctx context.Context, token string) (Session, error) {
	if token == "" || len(token) > maxRefreshTokenLen {
		return Session{}, ErrUnauthorized
	}
	hash := HashToken(token)
	// A concurrent refresh can rotate between the lookup and the update; look
	// the session up again then.
	for range rotateAttempts {
		rec, ok, err := s.store.SessionByTokenHash(ctx, hash)
		if err != nil {
			return Session{}, err
		}
		previous := false
		if !ok {
			rec, ok, err = s.store.SessionByPrevTokenHash(ctx, hash)
			if err != nil {
				return Session{}, err
			}
			if !ok {
				return Session{}, ErrUnauthorized
			}
			previous = true
		}
		now := s.clock.Now()
		if now.UnixMilli() >= rec.ExpiresAt {
			return Session{}, ErrUnauthorized
		}
		if previous && now.Sub(time.UnixMilli(rec.RotatedAt)) > RefreshReuseWindow {
			if _, err := s.store.DeleteUserSession(ctx, rec.UserID, rec.ID); err != nil {
				return Session{}, err
			}
			s.log.WarnContext(ctx, "old refresh token reused: session deleted", "sessionId", rec.ID, "userId", rec.UserID)
			return Session{}, ErrUnauthorized
		}
		refresh, err := newRefreshToken()
		if err != nil {
			return Session{}, err
		}
		expires := now.Add(SessionTTL)
		pair, err := s.tokenPair(rec.UserID, rec.ID, refresh, expires)
		if err != nil {
			return Session{}, err
		}
		rotated, err := s.store.RotateSession(ctx, db.Rotation{
			ID: rec.ID, CurrentHash: rec.TokenHash, NewHash: HashToken(refresh),
			Now: now.UnixMilli(), ExpiresAt: expires.UnixMilli(),
		})
		if err != nil {
			return Session{}, err
		}
		if rotated {
			return pair, nil
		}
	}
	return Session{}, errors.New("auth: refresh: session kept changing")
}

// Logout deletes the session of a refresh token (current or previous). An
// unknown token is not an error.
func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" || len(token) > maxRefreshTokenLen {
		return nil
	}
	return s.store.DeleteSessionByRefreshHash(ctx, HashToken(token))
}
