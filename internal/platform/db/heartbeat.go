package db

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Installation is one app installation as reported by a heartbeat.
type Installation struct {
	ID          string
	Platform    string
	Flavor      string
	AppVersion  string
	BuildNumber int64
	OSVersion   string
	DeviceModel string
	Locale      string
	PushEnabled bool
	UserID      string // "" = not signed in
}

// UpsertInstallation inserts the installation or overwrites everything but
// first_seen_at with the latest report (user_id becomes NULL when UserID is "").
//
// Upsert = chưa có thì thêm, có rồi thì cập nhật (@Upsert của Room). Mỗi bản cài app chỉ có một dòng.
func (d *DB) UpsertInstallation(ctx context.Context, in Installation, nowMillis int64) error {
	var push int64
	if in.PushEnabled {
		push = 1
	}
	err := d.WriteQ.UpsertInstallation(ctx, sqlc.UpsertInstallationParams{
		InstallationID: in.ID, Platform: in.Platform, Flavor: in.Flavor, AppVersion: in.AppVersion,
		BuildNumber: in.BuildNumber, OsVersion: in.OSVersion, DeviceModel: in.DeviceModel, Locale: in.Locale,
		PushEnabled: push, UserID: sql.NullString{String: in.UserID, Valid: in.UserID != ""},
		FirstSeenAt: nowMillis, LastSeenAt: nowMillis,
	})
	if err != nil {
		return fmt.Errorf("upsert installation: %w", err)
	}
	return nil
}

// DeleteInstallationsSeenBefore removes installations whose last heartbeat is
// older than cutoff (epoch millis) and returns how many.
func (d *DB) DeleteInstallationsSeenBefore(ctx context.Context, cutoff int64) (int64, error) {
	n, err := d.WriteQ.DeleteInstallationsSeenBefore(ctx, cutoff)
	if err != nil {
		return 0, fmt.Errorf("delete old installations: %w", err)
	}
	return n, nil
}
