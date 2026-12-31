package auth

// Phiên đăng nhập của /admin, chỉ trong RAM: deploy bản mới là phải đăng nhập lại. Không liên quan session của app.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
)

// sessions keeps live admin sessions in memory: sha256(token) -> absolute
// expiry. A restart logs everyone out (design.md §8b).
type sessions struct {
	clk clock.Clock
	mu  sync.Mutex
	m   map[string]time.Time
}

func newSessions(clk clock.Clock) *sessions {
	return &sessions{clk: clk, m: map[string]time.Time{}}
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// create returns a new random 32-byte token (base64url) valid for SessionTTL.
func (s *sessions) create() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("random token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(b[:])
	now := s.clk.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, exp := range s.m { // sweep
		if !now.Before(exp) {
			delete(s.m, k)
		}
	}
	s.m[hashToken(token)] = now.Add(SessionTTL)
	return token, nil
}

func (s *sessions) valid(token string) bool {
	if token == "" {
		return false
	}
	k := hashToken(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.m[k]
	if !ok {
		return false
	}
	if !s.clk.Now().Before(exp) {
		delete(s.m, k)
		return false
	}
	return true
}

func (s *sessions) delete(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, hashToken(token))
}
