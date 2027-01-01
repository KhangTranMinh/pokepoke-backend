package db

// Câu đọc cho /admin/crm/journeys (docs/design.md §13.8); dữ liệu giả: journey_demo.go. Luật (bước, phiên,
// phễu) ở internal/feature/crm/journey.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// JourneyEvent is an event as the flow and funnel analyses need it.
type JourneyEvent struct {
	UserID, InstallationID, SessionID string // "" = none
	Seq                               int64  // 0 = server event
	Name                              string
	Detail                            string // screen of screen_viewed, kind of a payment event
	OccurredAt                        int64  // epoch millis
	Demo                              bool
	Platform                          string // of the installation, "" = unknown
}

// JourneyQuery selects events of [Since, Until) with one of Names.
type JourneyQuery struct {
	Since, Until     int64
	Names            []string
	DemoMin, DemoMax int64 // 0..1 = all, 0..0 = real only, 1..1 = demo only
	Limit            int   // the newest ones
}

// JourneyEvents returns the newest events of q, newest first.
func (d *DB) JourneyEvents(ctx context.Context, q JourneyQuery) ([]JourneyEvent, error) {
	rows, err := d.ReadQ.ListJourneyEvents(ctx, sqlc.ListJourneyEventsParams{
		Since: q.Since, Until: q.Until, DemoMin: q.DemoMin, DemoMax: q.DemoMax, Names: "," + strings.Join(q.Names, ",") + ",", RowLimit: int64(q.Limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list journey events: %w", err)
	}
	out := make([]JourneyEvent, len(rows))
	for i, r := range rows {
		out[i] = JourneyEvent{
			UserID: r.UserID, InstallationID: r.InstallationID, SessionID: r.SessionID, Seq: r.Seq, Name: r.Name,
			Detail: r.Detail, OccurredAt: r.OccurredAt, Demo: r.Demo != 0, Platform: r.Platform,
		}
	}
	return out, nil
}

// TimelineEvent is one event of one account.
type TimelineEvent struct {
	ID, InstallationID, SessionID string
	Seq                           int64
	Name, Source, Properties      string
	OccurredAt                    int64
	Platform                      string
}

// UserTimeline returns the events of userID from since on, newest first, that
// come before (beforeAt, beforeID) in that order.
func (d *DB) UserTimeline(ctx context.Context, userID string, since, beforeAt int64, beforeID string, limit int) ([]TimelineEvent, error) {
	rows, err := d.ReadQ.ListUserTimeline(ctx, sqlc.ListUserTimelineParams{
		UserID: nullString(userID), Since: since, BeforeAt: beforeAt, BeforeID: beforeID, RowLimit: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list user timeline: %w", err)
	}
	out := make([]TimelineEvent, len(rows))
	for i, r := range rows {
		out[i] = TimelineEvent{
			ID: r.ID, InstallationID: r.InstallationID, SessionID: r.SessionID, Seq: r.Seq, Name: r.Name,
			Source: r.Source, Properties: r.Properties, OccurredAt: r.OccurredAt, Platform: r.Platform,
		}
	}
	return out, nil
}

// LastUserEventAt is when the newest event of this name of userID happened; 0 = never.
func (d *DB) LastUserEventAt(ctx context.Context, userID, name string) (int64, error) {
	at, err := d.ReadQ.LastUserEventAt(ctx, sqlc.LastUserEventAtParams{UserID: nullString(userID), Name: name})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("last user event: %w", err)
	}
	return at, nil
}

// UserDevice is an installation whose latest heartbeat was signed in as the user.
type UserDevice struct {
	InstallationID, Platform, Flavor, AppVersion, OSVersion, DeviceModel, Locale string
	PushEnabled                                                                  bool
	LastSeenAt                                                                   int64
}

// UserDevices returns at most 20 installations of userID, last seen first.
func (d *DB) UserDevices(ctx context.Context, userID string) ([]UserDevice, error) {
	rows, err := d.ReadQ.ListUserInstallations(ctx, nullString(userID))
	if err != nil {
		return nil, fmt.Errorf("list user installations: %w", err)
	}
	out := make([]UserDevice, len(rows))
	for i, r := range rows {
		out[i] = UserDevice{
			InstallationID: r.InstallationID, Platform: r.Platform, Flavor: r.Flavor, AppVersion: r.AppVersion,
			OSVersion: r.OsVersion, DeviceModel: r.DeviceModel, Locale: r.Locale, PushEnabled: r.PushEnabled != 0, LastSeenAt: r.LastSeenAt,
		}
	}
	return out, nil
}
