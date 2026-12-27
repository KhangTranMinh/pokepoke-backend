package flags

import (
	"testing"

	featureflags "github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
)

func TestUnseen_OnlyWhenNobodyGetsTheFeature(t *testing.T) {
	if got := unseen(featureflags.Settings{Enabled: true, Android: true, Percent: 1}, 0); got != "" {
		t.Errorf("1%%: %q", got)
	}
	if unseen(featureflags.Settings{Enabled: true, Percent: 100}, 0) == "" {
		t.Error("no warning with both platforms off")
	}
}
