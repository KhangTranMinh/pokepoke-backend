package sharedui

import (
	"context"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
)

// Identity is who is signed in. The zero Identity may open nothing but the
// list of the areas.
type Identity struct {
	Username string
	Full     bool   // opens every area and manages the other accounts
	Area     string // the one area (menu.Area.Dir) of an account that is not Full
}

// Areas are the areas this account may open.
func (i Identity) Areas() []menu.Area {
	var out []menu.Area
	for _, a := range menu.Areas() {
		if i.Full || a.Dir() == i.Area {
			out = append(out, a)
		}
	}
	return out
}

// MayOpen reports whether this account may use the route at path. What belongs
// to no area is for a Full account only, so a new page is closed until it is
// given an area.
func (i Identity) MayOpen(path string) bool {
	if i.Full || path == menu.PathHome || path == menu.PathHome+"/{$}" {
		return true
	}
	for _, a := range i.Areas() {
		if path == a.Path() || strings.HasPrefix(path, a.Path()+"/") {
			return true
		}
	}
	return false
}

type identityKey struct{}

// WithIdentity puts the signed-in account on the context of a request.
func WithIdentity(ctx context.Context, i Identity) context.Context {
	return context.WithValue(ctx, identityKey{}, i)
}

// IdentityFrom is the signed-in account of a request.
func IdentityFrom(ctx context.Context) Identity {
	i, _ := ctx.Value(identityKey{}).(Identity)
	return i
}

// Actor is the username written with every change.
func (s *Screen) Actor(ctx context.Context) string { return IdentityFrom(ctx).Username }
