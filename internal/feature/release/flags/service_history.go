package flags

import (
	"context"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Settings returns the values in effect for key (the defaults, off, when it was
// never saved) and the number of individually enabled users.
func (s *Service) Settings(key string) (Settings, int) {
	snap := s.state.Load()
	v, ok := snap.flags[key]
	if !ok {
		v = db.DefaultFlagValues
	}
	return v, len(snap.users[key])
}

// Users returns the individually enabled users of key.
func (s *Service) Users(ctx context.Context, key string) ([]db.FlagUser, error) {
	u, err := s.store.FeatureFlagUsers(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("feature flag users: %w", err)
	}
	return u, nil
}

// History returns the newest changes of key, or of every flag when key is "".
func (s *Service) History(ctx context.Context, key string, limit int) ([]db.FlagHistoryEntry, error) {
	h, err := s.store.FeatureFlagHistory(ctx, key, min(limit, maxHistory))
	if err != nil {
		return nil, fmt.Errorf("feature flag history: %w", err)
	}
	return h, nil
}
