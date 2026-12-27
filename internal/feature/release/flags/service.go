package flags

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Settings are the values of one flag.
type Settings = db.FlagValues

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

// ValidationError holds one message per rejected field.
type ValidationError map[string]string

func (e ValidationError) Error() string {
	parts := make([]string, 0, len(e))
	for _, f := range []string{FieldMinAndroid, FieldMinIOS, FieldPercent} {
		if m, ok := e[f]; ok {
			parts = append(parts, f+": "+m)
		}
	}
	return "invalid feature flag: " + strings.Join(parts, "; ")
}

// Parse builds Settings from form values; the error is a ValidationError. An
// empty minimum version means any (0.0.0).
func Parse(enabled, android, ios bool, minAndroid, minIOS, percent string) (Settings, error) {
	s := Settings{Enabled: enabled, Android: android, IOS: ios, MinAndroid: minAndroid, MinIOS: minIOS}
	if s.MinAndroid == "" {
		s.MinAndroid = appconfig.NoMinimum
	}
	if s.MinIOS == "" {
		s.MinIOS = appconfig.NoMinimum
	}
	n, err := strconv.Atoi(percent)
	if err != nil {
		n = -1
	}
	s.Percent = n
	return s, Validate(s)
}

// Validate checks settings before they are stored.
func Validate(s Settings) error {
	errs := ValidationError{}
	for field, raw := range map[string]string{FieldMinAndroid: s.MinAndroid, FieldMinIOS: s.MinIOS} {
		// Only the plain triple: a suffix would be ignored when comparing.
		if v, ok := appconfig.ParseVersion(raw); !ok || v.String() != raw {
			errs[field] = "must be MAJOR.MINOR.PATCH, e.g. 1.6.0, or empty for any version"
		}
	}
	if s.Percent < 0 || s.Percent > 100 {
		errs[FieldPercent] = "must be a whole number from 0 to 100"
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// Store keeps the flags, their users and history (implemented by *db.DB).
type Store interface {
	FeatureFlags(ctx context.Context) (map[string]db.FlagValues, error)
	FeatureFlagUserIDs(ctx context.Context) (map[string][]string, error)
	SaveFeatureFlag(ctx context.Context, c db.FlagChange, v db.FlagValues) (db.FlagValues, bool, error)
	SetFeatureFlagUser(ctx context.Context, c db.FlagChange, userID string, on bool) (bool, error)
	FeatureFlagUsers(ctx context.Context, key string) ([]db.FlagUser, error)
	FeatureFlagHistory(ctx context.Context, key string, limit int) ([]db.FlagHistoryEntry, error)
	GetUser(ctx context.Context, id string) (db.User, bool, error)
	GetUserByEmail(ctx context.Context, email string) (db.User, bool, error)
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
// Đọc cờ không chạm DB. Sửa ở /admin/features xong thì thay bản trong RAM, có hiệu lực ngay.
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

// Enabled reports whether key is on for the caller. An unknown key is off.
func (s *Service) Enabled(_ context.Context, key string, subject Subject) bool {
	if _, ok := Lookup(key); !ok {
		return false
	}
	return s.state.Load().enabled(key, subject)
}

// All evaluates every declared key for the caller, from one snapshot.
func (s *Service) All(_ context.Context, subject Subject) map[string]bool {
	snap := s.state.Load()
	out := make(map[string]bool, len(definitions))
	for _, d := range definitions {
		out[d.Key] = snap.enabled(d.Key, subject)
	}
	return out
}

func (p *snapshot) enabled(key string, subject Subject) bool {
	v, ok := p.flags[key]
	if !ok {
		return false
	}
	return evaluate(key, v, subject.UserID != "" && p.users[key][subject.UserID], subject)
}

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

// Users returns the individually enabled users of key.
func (s *Service) Users(ctx context.Context, key string) ([]db.FlagUser, error) {
	u, err := s.store.FeatureFlagUsers(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("feature flag users: %w", err)
	}
	return u, nil
}

// UserByEmail finds an account by its exact email; false when there is none.
func (s *Service) UserByEmail(ctx context.Context, email string) (db.User, bool, error) {
	u, ok, err := s.store.GetUserByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		return db.User{}, false, fmt.Errorf("find user by email: %w", err)
	}
	return u, ok, nil
}

// User returns an account by id; false when there is none.
func (s *Service) User(ctx context.Context, id string) (db.User, bool, error) {
	u, ok, err := s.store.GetUser(ctx, id)
	if err != nil {
		return db.User{}, false, fmt.Errorf("find user: %w", err)
	}
	return u, ok, nil
}

// History returns the newest changes of key, or of every flag when key is "".
func (s *Service) History(ctx context.Context, key string, limit int) ([]db.FlagHistoryEntry, error) {
	h, err := s.store.FeatureFlagHistory(ctx, key, min(limit, maxHistory))
	if err != nil {
		return nil, fmt.Errorf("feature flag history: %w", err)
	}
	return h, nil
}
