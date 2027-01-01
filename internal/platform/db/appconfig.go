package db

// Phiên bản app tối thiểu / mới nhất theo platform, sửa ở /admin/release/app-versions. Mỗi lần đổi ghi thêm một dòng lịch sử.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// AppValues are the version rules of one platform. An empty string is "not
// set" (NULL for latest version and update URL).
type AppValues struct {
	MinVersion, LatestVersion, UpdateURL string
}

// noAppValues is what a platform without a row has.
var noAppValues = AppValues{MinVersion: "0.0.0"}

// AppConfigChange is one change of the version gate (also a history entry).
type AppConfigChange struct {
	Platform  string
	Old, New  AppValues // Old is filled by SaveAppConfig
	ChangedAt int64     // epoch millis
	ChangedBy string
	RequestID string
}

// AppConfig returns the stored rules by platform; a platform never saved is absent.
func (d *DB) AppConfig(ctx context.Context) (map[string]AppValues, error) {
	rows, err := d.ReadQ.ListAppConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("list app config: %w", err)
	}
	out := make(map[string]AppValues, len(rows))
	for _, r := range rows {
		out[r.Platform] = AppValues{MinVersion: r.MinVersion, LatestVersion: r.LatestVersion.String, UpdateURL: r.UpdateUrl.String}
	}
	return out, nil
}

// SaveAppConfig stores c.New and its history entry in one transaction and
// returns c with Old set. When nothing would change it writes nothing and
// reports false.
func (d *DB) SaveAppConfig(ctx context.Context, c AppConfigChange) (_ AppConfigChange, changed bool, err error) {
	tx, err := d.Write.BeginTx(ctx, nil)
	if err != nil {
		return c, false, fmt.Errorf("begin app config tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	q := d.WriteQ.WithTx(tx)

	c.Old = noAppValues
	switch r, err := q.GetAppConfig(ctx, c.Platform); {
	case err == nil:
		c.Old = AppValues{MinVersion: r.MinVersion, LatestVersion: r.LatestVersion.String, UpdateURL: r.UpdateUrl.String}
	case !errors.Is(err, sql.ErrNoRows):
		return c, false, fmt.Errorf("get app config: %w", err)
	}
	// Struct chỉ gồm giá trị thì so sánh bằng == được, như data class.
	if c.Old == c.New {
		return c, false, nil
	}
	if err := q.UpsertAppConfig(ctx, sqlc.UpsertAppConfigParams{
		Platform: c.Platform, MinVersion: c.New.MinVersion,
		LatestVersion: nullString(c.New.LatestVersion), UpdateUrl: nullString(c.New.UpdateURL),
		UpdatedAt: c.ChangedAt, UpdatedBy: c.ChangedBy,
	}); err != nil {
		return c, false, fmt.Errorf("upsert app config: %w", err)
	}
	if err := q.InsertAppConfigHistory(ctx, sqlc.InsertAppConfigHistoryParams{
		Platform:      c.Platform,
		OldMinVersion: c.Old.MinVersion, OldLatestVersion: nullString(c.Old.LatestVersion), OldUpdateUrl: nullString(c.Old.UpdateURL),
		NewMinVersion: c.New.MinVersion, NewLatestVersion: nullString(c.New.LatestVersion), NewUpdateUrl: nullString(c.New.UpdateURL),
		ChangedAt: c.ChangedAt, ChangedBy: c.ChangedBy, RequestID: c.RequestID,
	}); err != nil {
		return c, false, fmt.Errorf("insert app config history: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return c, false, fmt.Errorf("commit app config tx: %w", err)
	}
	return c, true, nil
}

// AppConfigHistory returns the newest limit changes, newest first.
func (d *DB) AppConfigHistory(ctx context.Context, limit int) ([]AppConfigChange, error) {
	rows, err := d.ReadQ.ListAppConfigHistory(ctx, int64(limit))
	if err != nil {
		return nil, fmt.Errorf("list app config history: %w", err)
	}
	out := make([]AppConfigChange, len(rows))
	for i, r := range rows {
		out[i] = AppConfigChange{
			Platform:  r.Platform,
			Old:       AppValues{MinVersion: r.OldMinVersion, LatestVersion: r.OldLatestVersion.String, UpdateURL: r.OldUpdateUrl.String},
			New:       AppValues{MinVersion: r.NewMinVersion, LatestVersion: r.NewLatestVersion.String, UpdateURL: r.NewUpdateUrl.String},
			ChangedAt: r.ChangedAt, ChangedBy: r.ChangedBy, RequestID: r.RequestID,
		}
	}
	return out, nil
}

func nullString(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }
