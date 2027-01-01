package auth

import (
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/fakes"
)

func TestSessions_ValidUntilExpiryAndDeletable(t *testing.T) {
	clk := fakes.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	who := sharedui.Identity{Username: "ann", Area: "crm"}
	s := newSessions(clk)
	valid := func(token string) bool { got, ok := s.find(token); return ok && got == who }
	tok, err := s.create(who)
	if err != nil {
		t.Fatal(err)
	}
	if !valid(tok) || valid("") || valid(tok+"x") {
		t.Fatal("validity wrong")
	}
	s.delete(tok)
	if valid(tok) {
		t.Fatal("deleted session still valid")
	}
	tok, _ = s.create(who)
	clk.Advance(SessionTTL)
	if valid(tok) {
		t.Fatal("expired session valid")
	}
	if tok2, _ := s.create(who); len(s.m) != 1 || !valid(tok2) {
		t.Fatalf("expired sessions were not swept: %d", len(s.m))
	}
}

func TestSessions_DeleteOfEndsEverySessionOfOneAccount(t *testing.T) {
	s := newSessions(fakes.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)))
	a1, _ := s.create(sharedui.Identity{Username: "ann"})
	a2, _ := s.create(sharedui.Identity{Username: "ann"})
	b, _ := s.create(sharedui.Identity{Username: "bob"})
	s.deleteOf("ann")
	for token, want := range map[string]bool{a1: false, a2: false, b: true} {
		if _, ok := s.find(token); ok != want {
			t.Errorf("live = %v, want %v", ok, want)
		}
	}
}
