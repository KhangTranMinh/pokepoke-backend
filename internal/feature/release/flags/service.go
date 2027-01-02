package flags

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Field names of a ValidationError.
const (
	FieldMinAndroid = "min_android"
	FieldMinIOS     = "min_ios"
	FieldPercent    = "percent"
)

// maxHistory bounds History.
const maxHistory = 100

// ErrUnknownKey is returned for a key that is not declared in code.
var ErrUnknownKey = errors.New("flags: unknown feature key")

// Store keeps the flags, their users and history (implemented by *db.DB).
type Store interface {
	FeatureFlags(ctx context.Context) (map[string]db.FlagValues, error)
	FeatureFlagUserIDs(ctx context.Context) (map[string][]string, error)
	SaveFeatureFlag(ctx context.Context, c db.FlagChange, v db.FlagValues) (db.FlagValues, bool, error)
	SetFeatureFlagUser(ctx context.Context, c db.FlagChange, userID string, on bool) (bool, error)
	FeatureFlagUsers(ctx context.Context, key string) ([]db.FlagUser, error)
	FeatureFlagHistory(ctx context.Context, key string, limit int) ([]db.FlagHistoryEntry, error)
}

// snapshot is immutable once published.
type snapshot struct {
	flags map[string]Settings
	users map[string]map[string]bool // key -> user ids
}

// Service holds the flags in memory: they are read on every request. It is the
// only writer and there is one process per environment, so the snapshot is
// loaded once and replaced after each write (no periodic reload).
//
// Đọc cờ không chạm DB. Sửa ở /admin/release/flags xong thì thay bản trong RAM, có hiệu lực ngay.
type Service struct {
	store Store
	clk   clock.Clock
	log   *slog.Logger

	mu    sync.Mutex // serialises writes, so the snapshot follows the database
	state atomic.Pointer[snapshot]
}

// NewService loads the stored flags.
func NewService(ctx context.Context, store Store, clk clock.Clock, log *slog.Logger) (*Service, error) {
	stored, err := store.FeatureFlags(ctx)
	if err != nil {
		return nil, fmt.Errorf("load feature flags: %w", err)
	}
	ids, err := store.FeatureFlagUserIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("load feature flag users: %w", err)
	}
	snap := &snapshot{flags: stored, users: map[string]map[string]bool{}}
	for key, list := range ids {
		set := make(map[string]bool, len(list))
		for _, id := range list {
			set[id] = true
		}
		snap.users[key] = set
	}
	s := &Service{store: store, clk: clk, log: log}
	s.state.Store(snap)
	return s, nil
}
