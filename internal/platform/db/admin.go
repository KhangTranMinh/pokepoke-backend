package db

// Các câu đọc cho trang /admin. App không dùng file này; có thể bỏ qua ở lần đọc đầu.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Read-only queries for the /admin dashboard (docs/design.md §8b).

// CatalogStats is the catalog and image cache summary.
type CatalogStats struct {
	Pokemon        int64
	SyncedAtMillis int64 // 0 = never synced
	ImagesCached   int64
	ImagesPending  int64
	ImagesMissing  int64
}

// AdminCatalogStats returns the visible Pokémon count, the last catalog sync
// and the image status counts.
func (d *DB) AdminCatalogStats(ctx context.Context) (CatalogStats, error) {
	var s CatalogStats
	n, err := d.ReadQ.CountVisiblePokemon(ctx)
	if err != nil {
		return s, fmt.Errorf("count pokemon: %w", err)
	}
	s.Pokemon = n
	st, err := d.ReadQ.GetSyncState(ctx, CatalogSyncedKey)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return s, fmt.Errorf("get sync state: %w", err)
	default:
		s.SyncedAtMillis = st.UpdatedAt
	}
	rows, err := d.ReadQ.CountImagesByStatus(ctx)
	if err != nil {
		return s, fmt.Errorf("count images: %w", err)
	}
	for _, r := range rows {
		switch r.ImageStatus {
		case "cached":
			s.ImagesCached = r.N
		case "pending":
			s.ImagesPending = r.N
		case "missing":
			s.ImagesMissing = r.N
		}
	}
	return s, nil
}

// CountActiveInstallations counts installations with a heartbeat at or after since (epoch millis).
func (d *DB) CountActiveInstallations(ctx context.Context, sinceMillis int64) (int64, error) {
	n, err := d.ReadQ.CountInstallationsSince(ctx, sinceMillis)
	if err != nil {
		return 0, fmt.Errorf("count active installations: %w", err)
	}
	return n, nil
}

// BreakdownRow counts active installations of one platform x flavor x version.
type BreakdownRow struct {
	Platform, Flavor, AppVersion  string
	Active1d, Active7d, Active30d int64
}

// InstallationBreakdown counts active installations over 24 hours / 7 days / 30 days before now.
func (d *DB) InstallationBreakdown(ctx context.Context, now time.Time) ([]BreakdownRow, error) {
	rows, err := d.ReadQ.InstallationBreakdown(ctx, sqlc.InstallationBreakdownParams{
		Since1d:  now.Add(-24 * time.Hour).UnixMilli(),
		Since7d:  now.Add(-7 * 24 * time.Hour).UnixMilli(),
		Since30d: now.Add(-30 * 24 * time.Hour).UnixMilli(),
	})
	if err != nil {
		return nil, fmt.Errorf("installation breakdown: %w", err)
	}
	out := make([]BreakdownRow, len(rows))
	for i, r := range rows {
		out[i] = BreakdownRow{r.Platform, r.Flavor, r.AppVersion, r.Active1d, r.Active7d, r.Active30d}
	}
	return out, nil
}

// InstallationRow is one app installation for the devices table. It never
// carries the user id or email, only whether someone is signed in.
type InstallationRow struct {
	ID                      string
	Platform, Flavor        string
	AppVersion              string
	BuildNumber             int64
	OSVersion, DeviceModel  string
	Locale                  string
	PushEnabled, SignedIn   bool
	FirstSeenAt, LastSeenAt int64 // epoch millis
}

// ListInstallations returns one page of installations, newest heartbeat first.
// Empty platform / flavor mean "any". total is the count under the filter.
func (d *DB) ListInstallations(ctx context.Context, platform, flavor string, limit, offset int) (rows []InstallationRow, total int64, err error) {
	total, err = d.ReadQ.CountInstallationsFiltered(ctx, sqlc.CountInstallationsFilteredParams{Platform: platform, Flavor: flavor})
	if err != nil {
		return nil, 0, fmt.Errorf("count installations: %w", err)
	}
	list, err := d.ReadQ.ListInstallations(ctx, sqlc.ListInstallationsParams{
		Platform: platform, Flavor: flavor, PageSize: int64(limit), PageOffset: int64(offset),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list installations: %w", err)
	}
	for _, r := range list {
		rows = append(rows, InstallationRow{
			ID: r.InstallationID, Platform: r.Platform, Flavor: r.Flavor, AppVersion: r.AppVersion,
			BuildNumber: r.BuildNumber, OSVersion: r.OsVersion, DeviceModel: r.DeviceModel, Locale: r.Locale,
			PushEnabled: r.PushEnabled != 0, SignedIn: r.SignedIn, FirstSeenAt: r.FirstSeenAt, LastSeenAt: r.LastSeenAt,
		})
	}
	return rows, total, nil
}

// PushSendRow is one handled push slot.
type PushSendRow struct {
	Topic       string
	SlotAt      int64 // epoch millis
	PokemonID   int64
	PokemonName string
	Status      string
	MessageID   string
	UpdatedAt   int64
}

// ListPushSends returns one page of push_sends, newest slot first. Empty topic
// / status mean "any".
func (d *DB) ListPushSends(ctx context.Context, topic, status string, limit, offset int) (rows []PushSendRow, total int64, err error) {
	total, err = d.ReadQ.CountPushSendsFiltered(ctx, sqlc.CountPushSendsFilteredParams{Topic: topic, Status: status})
	if err != nil {
		return nil, 0, fmt.Errorf("count push sends: %w", err)
	}
	list, err := d.ReadQ.ListPushSends(ctx, sqlc.ListPushSendsParams{
		Topic: topic, Status: status, PageSize: int64(limit), PageOffset: int64(offset),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list push sends: %w", err)
	}
	for _, r := range list {
		rows = append(rows, PushSendRow{
			Topic: r.Topic, SlotAt: r.SlotAt, PokemonID: r.PokemonID, PokemonName: r.PokemonName,
			Status: r.Status, MessageID: r.MessageID, UpdatedAt: r.UpdatedAt,
		})
	}
	return rows, total, nil
}

// PushCounts counts push slots by outcome.
type PushCounts struct{ Sent, Failed, Pending int64 }

// PushCountsSince counts push slots at or after since (epoch millis).
func (d *DB) PushCountsSince(ctx context.Context, sinceMillis int64) (PushCounts, error) {
	rows, err := d.ReadQ.CountPushSendsByStatusSince(ctx, sinceMillis)
	if err != nil {
		return PushCounts{}, fmt.Errorf("count push sends: %w", err)
	}
	var c PushCounts
	for _, r := range rows {
		switch r.Status {
		case PushSent:
			c.Sent = r.N
		case PushFailed:
			c.Failed = r.N
		case PushPending:
			c.Pending = r.N
		}
	}
	return c, nil
}

// LastPushSend is the newest slot of a topic.
type LastPushSend struct {
	SlotAt int64
	Status string
}

// LastPushSends returns the newest slot of every topic that has any.
func (d *DB) LastPushSends(ctx context.Context) (map[string]LastPushSend, error) {
	rows, err := d.ReadQ.LastPushSendPerTopic(ctx)
	if err != nil {
		return nil, fmt.Errorf("last push sends: %w", err)
	}
	out := make(map[string]LastPushSend, len(rows))
	for _, r := range rows {
		out[r.Topic] = LastPushSend{SlotAt: r.SlotAt, Status: r.Status}
	}
	return out, nil
}
