package db

// Cờ bật/tắt tính năng, sửa ở /admin/release/flags. Mỗi lần đổi ghi thêm một dòng lịch sử.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Actions of a feature flag history entry.
const (
	FlagUpdated     = "update"
	FlagUserAdded   = "add_user"
	FlagUserRemoved = "remove_user"
)

// FlagValues are the settings of one feature flag.
type FlagValues struct {
	Enabled            bool // master switch
	Android, IOS       bool
	MinAndroid, MinIOS string // MAJOR.MINOR.PATCH; 0.0.0 = any
	Percent            int    // rollout, 0 to 100
}

// DefaultFlagValues is what a flag without a row has: off.
var DefaultFlagValues = FlagValues{Android: true, IOS: true, MinAndroid: "0.0.0", MinIOS: "0.0.0"}

// String is the readable form stored in the history.
func (v FlagValues) String() string {
	yesNo := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	return fmt.Sprintf("on=%s android=%s (min %s) ios=%s (min %s) rollout=%d%%",
		yesNo(v.Enabled), yesNo(v.Android), v.MinAndroid, yesNo(v.IOS), v.MinIOS, v.Percent)
}

// FlagChange is one write to a flag or its user list.
type FlagChange struct {
	Key       string
	ChangedAt int64 // epoch millis
	ChangedBy string
	RequestID string
}

// FlagUser is a user who has a feature switched on individually.
type FlagUser struct {
	ID, Email, DisplayName string
	AddedAt                int64
	AddedBy                string
}

// FlagHistoryEntry is one line of the change history. UserEmail is empty for a
// settings change and for a deleted account.
type FlagHistoryEntry struct {
	Key, Action, Old, New, UserEmail string
	ChangedAt                        int64
	ChangedBy, RequestID             string
}

func flagValues(r sqlc.FeatureFlag) FlagValues {
	return FlagValues{
		Enabled: r.Enabled != 0, Android: r.Android != 0, IOS: r.Ios != 0,
		MinAndroid: r.MinAndroidVersion, MinIOS: r.MinIosVersion, Percent: int(r.Percent),
	}
}

func boolToInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// FeatureFlags returns the stored flags by key; a key never saved is absent.
func (d *DB) FeatureFlags(ctx context.Context) (map[string]FlagValues, error) {
	rows, err := d.ReadQ.ListFeatureFlags(ctx)
	if err != nil {
		return nil, fmt.Errorf("list feature flags: %w", err)
	}
	out := make(map[string]FlagValues, len(rows))
	for _, r := range rows {
		out[r.Key] = flagValues(r)
	}
	return out, nil
}

// FeatureFlagUserIDs returns the individually enabled user ids of every key.
func (d *DB) FeatureFlagUserIDs(ctx context.Context) (map[string][]string, error) {
	rows, err := d.ReadQ.ListAllFeatureFlagUsers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list feature flag users: %w", err)
	}
	out := map[string][]string{}
	for _, r := range rows {
		out[r.Key] = append(out[r.Key], r.UserID)
	}
	return out, nil
}

// SaveFeatureFlag stores v and its history entry in one transaction and returns
// the previous values. When nothing would change it writes nothing and reports
// false.
func (d *DB) SaveFeatureFlag(ctx context.Context, c FlagChange, v FlagValues) (old FlagValues, changed bool, err error) {
	old = DefaultFlagValues
	tx, err := d.Write.BeginTx(ctx, nil)
	if err != nil {
		return old, false, fmt.Errorf("begin feature flag tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	q := d.WriteQ.WithTx(tx)

	switch r, err := q.GetFeatureFlag(ctx, c.Key); {
	case err == nil:
		old = flagValues(r)
	case !errors.Is(err, sql.ErrNoRows):
		return old, false, fmt.Errorf("get feature flag: %w", err)
	}
	if old == v {
		return old, false, nil
	}
	if err := q.UpsertFeatureFlag(ctx, sqlc.UpsertFeatureFlagParams{
		Key: c.Key, Enabled: boolToInt(v.Enabled), Android: boolToInt(v.Android), Ios: boolToInt(v.IOS),
		MinAndroidVersion: v.MinAndroid, MinIosVersion: v.MinIOS, Percent: int64(v.Percent),
		UpdatedAt: c.ChangedAt, UpdatedBy: c.ChangedBy,
	}); err != nil {
		return old, false, fmt.Errorf("upsert feature flag: %w", err)
	}
	if err := q.InsertFeatureFlagHistory(ctx, sqlc.InsertFeatureFlagHistoryParams{
		Key: c.Key, Action: FlagUpdated, OldValue: old.String(), NewValue: v.String(),
		ChangedAt: c.ChangedAt, ChangedBy: c.ChangedBy, RequestID: c.RequestID,
	}); err != nil {
		return old, false, fmt.Errorf("insert feature flag history: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return old, false, fmt.Errorf("commit feature flag tx: %w", err)
	}
	return old, true, nil
}

// SetFeatureFlagUser adds (on) or removes a user of a flag and records it. It
// reports false when the list already was that way.
func (d *DB) SetFeatureFlagUser(ctx context.Context, c FlagChange, userID string, on bool) (changed bool, err error) {
	tx, err := d.Write.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin feature flag user tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	q := d.WriteQ.WithTx(tx)

	var n int64
	action := FlagUserRemoved
	if on {
		action = FlagUserAdded
		n, err = q.InsertFeatureFlagUser(ctx, sqlc.InsertFeatureFlagUserParams{Key: c.Key, UserID: userID, AddedAt: c.ChangedAt, AddedBy: c.ChangedBy})
	} else {
		n, err = q.DeleteFeatureFlagUser(ctx, sqlc.DeleteFeatureFlagUserParams{Key: c.Key, UserID: userID})
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", action, err)
	}
	if n == 0 {
		return false, nil
	}
	if err := q.InsertFeatureFlagHistory(ctx, sqlc.InsertFeatureFlagHistoryParams{
		Key: c.Key, Action: action, UserID: nullString(userID),
		ChangedAt: c.ChangedAt, ChangedBy: c.ChangedBy, RequestID: c.RequestID,
	}); err != nil {
		return false, fmt.Errorf("insert feature flag history: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit feature flag user tx: %w", err)
	}
	return true, nil
}

// FeatureFlagUsers returns the users of a flag, most recently added first.
func (d *DB) FeatureFlagUsers(ctx context.Context, key string) ([]FlagUser, error) {
	rows, err := d.ReadQ.ListFeatureFlagUsers(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("list users of feature flag: %w", err)
	}
	out := make([]FlagUser, len(rows))
	for i, r := range rows {
		out[i] = FlagUser(r)
	}
	return out, nil
}

// FeatureFlagHistory returns the newest limit changes of key, or of every flag
// when key is empty.
func (d *DB) FeatureFlagHistory(ctx context.Context, key string, limit int) ([]FlagHistoryEntry, error) {
	rows, err := d.ReadQ.ListFeatureFlagHistory(ctx, sqlc.ListFeatureFlagHistoryParams{FlagKey: key, RowLimit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("list feature flag history: %w", err)
	}
	out := make([]FlagHistoryEntry, len(rows))
	for i, r := range rows {
		out[i] = FlagHistoryEntry{
			Key: r.Key, Action: r.Action, Old: r.OldValue, New: r.NewValue, UserEmail: r.UserEmail.String,
			ChangedAt: r.ChangedAt, ChangedBy: r.ChangedBy, RequestID: r.RequestID,
		}
	}
	return out, nil
}
