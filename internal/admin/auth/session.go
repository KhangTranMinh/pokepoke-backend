package auth

// Phiên đăng nhập của /admin, chỉ trong RAM: deploy bản mới là phải đăng nhập lại. Không liên quan session của app.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"maps"
	"sync"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
)

// sessions keeps live admin sessions in memory: sha256(token) -> who and
// until when. A restart logs everyone out (design.md §8b).
type sessions struct {
	clk clock.Clock
	mu  sync.Mutex
	m   map[string]session
}

type session struct {
	who     sharedui.Identity
	expires time.Time
}

func newSessions(clk clock.Clock) *sessions {
	return &sessions{clk: clk, m: map[string]session{}}
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// create returns a new random 32-byte token (base64url) of who, valid for SessionTTL.
func (s *sessions) create(who sharedui.Identity) (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("random token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(b[:])
	now := s.clk.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, one := range s.m { // sweep
		if !now.Before(one.expires) {
			delete(s.m, k)
		}
	}
	s.m[hashToken(token)] = session{who: who, expires: now.Add(SessionTTL)}
	return token, nil
}

// find returns whose live session token is; false when it is none.
func (s *sessions) find(token string) (sharedui.Identity, bool) {
	if token == "" {
		return sharedui.Identity{}, false
	}
	k := hashToken(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	one, ok := s.m[k]
	if !ok {
		return sharedui.Identity{}, false
	}
	if !s.clk.Now().Before(one.expires) {
		delete(s.m, k)
		return sharedui.Identity{}, false
	}
	return one.who, true
}

// deleteOf ends every session of username.
func (s *sessions) deleteOf(username string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.m, func(_ string, one session) bool { return one.who.Username == username })
}

func (s *sessions) delete(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, hashToken(token))
}
