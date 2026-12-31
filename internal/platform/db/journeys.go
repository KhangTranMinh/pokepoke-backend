package db

// Câu đọc / ghi cho /admin/journeys và dữ liệu giả của local / dev (docs/design.md §13.8). Luật (bước, phiên,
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

// DemoUser is a demo account with everything that belongs to it.
type DemoUser struct {
	ID, Email, DisplayName string // ID "" = a visitor who never signed in: installations and events only
	CreatedAt              int64
	Installations          []DemoInstallation
	Events                 []Event // Demo is implied; UserID as stored
	Credit                 []DemoCredit
}

// DemoInstallation is an app installation of demo data. Its push is always off.
type DemoInstallation struct {
	ID, Platform, AppVersion, OSVersion, DeviceModel, Locale string
	BuildNumber, FirstSeenAt, LastSeenAt                     int64
}

// DemoCredit is one line of a demo account's ledger.
type DemoCredit struct {
	Amount    int64
	Reason    string
	CreatedAt int64
}

// InsertDemoUserTx writes one demo user (or visitor) with all its rows.
func InsertDemoUserTx(ctx context.Context, tx *sql.Tx, u DemoUser) error {
	q := sqlc.New(tx)
	if u.ID != "" {
		if err := q.InsertDemoUser(ctx, sqlc.InsertDemoUserParams{ID: u.ID, Email: u.Email, DisplayName: u.DisplayName, CreatedAt: u.CreatedAt}); err != nil {
			return fmt.Errorf("insert demo user: %w", err)
		}
	}
	for _, i := range u.Installations {
		if err := q.InsertDemoInstallation(ctx, sqlc.InsertDemoInstallationParams{
			InstallationID: i.ID, Platform: i.Platform, AppVersion: i.AppVersion, BuildNumber: i.BuildNumber, OsVersion: i.OSVersion,
			DeviceModel: i.DeviceModel, Locale: i.Locale, UserID: nullString(u.ID), FirstSeenAt: i.FirstSeenAt, LastSeenAt: i.LastSeenAt,
		}); err != nil {
			return fmt.Errorf("insert demo installation: %w", err)
		}
	}
	for _, e := range u.Events {
		if err := q.InsertDemoEvent(ctx, sqlc.InsertDemoEventParams{
			ID: e.ID, UserID: nullString(e.UserID), InstallationID: nullString(e.InstallationID), SessionID: nullString(e.SessionID),
			Seq: sql.NullInt64{Int64: e.Seq, Valid: e.Seq != 0}, Name: e.Name, Source: e.Source, Properties: e.Properties,
			OccurredAt: e.OccurredAt, ReceivedAt: e.ReceivedAt,
		}); err != nil {
			return fmt.Errorf("insert demo event: %w", err)
		}
	}
	balance, at := int64(0), int64(0)
	for i, c := range u.Credit {
		balance, at = balance+c.Amount, c.CreatedAt
		if err := q.InsertDemoCreditEntry(ctx, sqlc.InsertDemoCreditEntryParams{
			UserID: u.ID, Amount: c.Amount, BalanceAfter: balance, Reason: c.Reason,
			IdempotencyKey: fmt.Sprintf("demo:%d", i), CreatedAt: c.CreatedAt,
		}); err != nil {
			return fmt.Errorf("insert demo credit entry: %w", err)
		}
	}
	if len(u.Credit) > 0 {
		if err := q.InsertDemoCreditAccount(ctx, sqlc.InsertDemoCreditAccountParams{UserID: u.ID, Balance: balance, UpdatedAt: at}); err != nil {
			return fmt.Errorf("insert demo credit account: %w", err)
		}
	}
	return nil
}

// DemoCounts counts the demo accounts and demo events that exist.
func (d *DB) DemoCounts(ctx context.Context) (users, events int64, err error) {
	if users, err = d.ReadQ.CountDemoUsers(ctx); err != nil {
		return 0, 0, fmt.Errorf("count demo users: %w", err)
	}
	if events, err = d.ReadQ.CountDemoEvents(ctx); err != nil {
		return 0, 0, fmt.Errorf("count demo events: %w", err)
	}
	return users, events, nil
}

// DeleteDemoBatch removes at most limit rows of each kind of demo data, in one
// transaction of its own each, and returns how many rows went. 0 = none left.
func (d *DB) DeleteDemoBatch(ctx context.Context, limit int) (int64, error) {
	var total int64
	for _, del := range []struct {
		what string
		run  func(context.Context, int64) (int64, error)
	}{
		{"events", d.WriteQ.DeleteDemoEvents},
		{"installations", d.WriteQ.DeleteDemoInstallations},
		{"users", d.WriteQ.DeleteDemoUsers},
	} {
		n, err := del.run(ctx, int64(limit))
		if err != nil {
			return total, fmt.Errorf("delete demo %s: %w", del.what, err)
		}
		total += n
		if n > 0 && del.what != "users" {
			return total, nil // users last, once their many events are gone
		}
	}
	return total, nil
}
