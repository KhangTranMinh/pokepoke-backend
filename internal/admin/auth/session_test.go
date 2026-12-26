package auth

import (
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/fakes"
)

func TestSessions_ValidUntilExpiryAndDeletable(t *testing.T) {
	clk := fakes.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	s := newSessions(clk)
	tok, err := s.create()
	if err != nil {
		t.Fatal(err)
	}
	if !s.valid(tok) || s.valid("") || s.valid(tok+"x") {
		t.Fatal("validity wrong")
	}
	s.delete(tok)
	if s.valid(tok) {
		t.Fatal("deleted session still valid")
	}
	tok, _ = s.create()
	clk.Advance(SessionTTL)
	if s.valid(tok) {
		t.Fatal("expired session valid")
	}
	if tok2, _ := s.create(); len(s.m) != 1 || !s.valid(tok2) {
		t.Fatalf("expired sessions were not swept: %d", len(s.m))
	}
}
