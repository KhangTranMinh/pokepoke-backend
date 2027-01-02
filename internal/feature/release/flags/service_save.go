package flags

import (
	"context"
	"fmt"
	"log/slog"
	"maps"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

func (s *Service) change(key, actor, requestID string) db.FlagChange {
	return db.FlagChange{Key: key, ChangedAt: s.clk.Now().UnixMilli(), ChangedBy: actor, RequestID: requestID}
}

// Save validates and stores the settings of key, records the change and puts it
// in effect. It reports false when the values were already in effect.
func (s *Service) Save(ctx context.Context, key string, v Settings, actor, requestID string) (bool, error) {
	if _, ok := Lookup(key); !ok {
		return false, ErrUnknownKey
	}
	if err := Validate(v); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, changed, err := s.store.SaveFeatureFlag(ctx, s.change(key, actor, requestID), v)
	if err != nil {
		return false, fmt.Errorf("save feature flag %s: %w", key, err)
	}
	if !changed {
		return false, nil
	}
	cur := s.state.Load()
	flags := maps.Clone(cur.flags)
	if flags == nil {
		flags = map[string]Settings{}
	}
	flags[key] = v
	s.state.Store(&snapshot{flags: flags, users: cur.users})
	s.log.LogAttrs(ctx, slog.LevelInfo, "feature flag saved",
		slog.String("requestId", requestID), slog.String("actor", actor), slog.String("feature", key),
		slog.String("old", old.String()), slog.String("new", v.String()))
	return true, nil
}

// SetUser switches key on individually for a user (on), or takes the user off
// the list. It reports false when the list already was that way.
func (s *Service) SetUser(ctx context.Context, key, userID string, on bool, actor, requestID string) (bool, error) {
	if _, ok := Lookup(key); !ok {
		return false, ErrUnknownKey
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed, err := s.store.SetFeatureFlagUser(ctx, s.change(key, actor, requestID), userID, on)
	if err != nil {
		return false, fmt.Errorf("set user of feature flag %s: %w", key, err)
	}
	if !changed {
		return false, nil
	}
	cur := s.state.Load()
	users := maps.Clone(cur.users)
	set := maps.Clone(users[key])
	if set == nil {
		set = map[string]bool{}
	}
	if on {
		set[userID] = true
	} else {
		delete(set, userID)
	}
	users[key] = set
	s.state.Store(&snapshot{flags: cur.flags, users: users})
	// The user id only: never the email.
	s.log.LogAttrs(ctx, slog.LevelInfo, "feature flag user changed",
		slog.String("requestId", requestID), slog.String("actor", actor), slog.String("feature", key),
		slog.String("userId", userID), slog.Bool("enabled", on))
	return true, nil
}
