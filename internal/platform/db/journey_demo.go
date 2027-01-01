package db

// Dữ liệu giả của local / dev cho /admin/crm/journeys (docs/design.md §13.8): ghi, đếm, xoá.

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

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
