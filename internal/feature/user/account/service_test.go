package account_test

import (
	"path/filepath"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/account"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

func TestService_FindsAccountsByIDAndExactEmail(t *testing.T) {
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := d.CreateUser(t.Context(), db.NewUser{ID: "u1", Email: "u1@example.com", DisplayName: "Ash", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	svc := account.NewService(d, clock.RealClock{})

	for email, want := range map[string]bool{" U1@Example.com ": true, "u1": false, "x@y.z": false} {
		if u, ok, err := svc.UserByEmail(t.Context(), email); err != nil || ok != want || (ok && u.ID != "u1") {
			t.Errorf("UserByEmail(%q) = %+v %v %v, want found = %v", email, u, ok, err, want)
		}
	}
	for id, want := range map[string]bool{"u1": true, "u2": false} {
		if u, ok, err := svc.User(t.Context(), id); err != nil || ok != want || (ok && u.Email != "u1@example.com") {
			t.Errorf("User(%q) = %+v %v %v, want found = %v", id, u, ok, err, want)
		}
	}

	_ = d.Close()
	if _, _, err := svc.UserByEmail(t.Context(), "u1@example.com"); err == nil {
		t.Error("UserByEmail hides a database error")
	}
	if _, _, err := svc.User(t.Context(), "u1"); err == nil {
		t.Error("User hides a database error")
	}
}
