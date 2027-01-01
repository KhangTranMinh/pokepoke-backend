package db

// Bảng events (docs/api.md §15). Mọi lần ghi nhận *sql.Tx của người gọi (xem InTx) để "hành động + sự kiện"
// cùng một transaction. Luật gắn user và danh sách sự kiện ở internal/feature/crm/events.

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// TxFunc runs inside a write transaction of the caller (see InTx for what it
// may not do).
type TxFunc func(tx *sql.Tx) error

// Event is a row of events. An empty UserID, InstallationID or SessionID, and
// a Seq of 0, are stored as NULL.
type Event struct {
	ID             string
	UserID         string
	InstallationID string
	SessionID      string
	Seq            int64
	Name           string
	Source         string // "client" or "server"
	Properties     string // JSON object
	OccurredAt     int64  // epoch millis
	ReceivedAt     int64  // epoch millis
}

// EventRow is an event as listed on /admin/crm/events. The user appears only as
// their email ("" = no user), which the page masks.
type EventRow struct {
	Event
	Email string
}

// EventCount is how many events of one name and source happened.
type EventCount struct {
	Name, Source string
	Day, Week    int64
}

// InsertEventTx stores e; false (nothing written) when the id already exists.
func InsertEventTx(ctx context.Context, tx *sql.Tx, e Event) (bool, error) {
	n, err := sqlc.New(tx).InsertEvent(ctx, sqlc.InsertEventParams{
		ID: e.ID, UserID: nullString(e.UserID), InstallationID: nullString(e.InstallationID), SessionID: nullString(e.SessionID),
		Seq: sql.NullInt64{Int64: e.Seq, Valid: e.Seq != 0}, Name: e.Name, Source: e.Source, Properties: e.Properties,
		OccurredAt: e.OccurredAt, ReceivedAt: e.ReceivedAt,
	})
	if err != nil {
		return false, fmt.Errorf("insert event: %w", err)
	}
	return n > 0, nil
}

// SessionEventUserTx returns the user that the events of this usage session and
// installation belong to; "" when none, or more than one (ambiguous).
func SessionEventUserTx(ctx context.Context, tx *sql.Tx, installationID, sessionID string) (string, error) {
	ids, err := sqlc.New(tx).ListSessionEventUsers(ctx, sqlc.ListSessionEventUsersParams{
		SessionID: nullString(sessionID), InstallationID: nullString(installationID),
	})
	if err != nil {
		return "", fmt.Errorf("session event user: %w", err)
	}
	if len(ids) != 1 {
		return "", nil
	}
	return ids[0].String, nil
}

// AttributeSessionEventsTx gives userID to the events of this usage session and
// installation that have no user, and returns how many.
func AttributeSessionEventsTx(ctx context.Context, tx *sql.Tx, userID, installationID, sessionID string) (int64, error) {
	n, err := sqlc.New(tx).AttributeSessionEvents(ctx, sqlc.AttributeSessionEventsParams{
		UserID: nullString(userID), SessionID: nullString(sessionID), InstallationID: nullString(installationID),
	})
	if err != nil {
		return 0, fmt.Errorf("attribute session events: %w", err)
	}
	return n, nil
}

// DeleteEventsBefore removes events that happened before beforeMillis.
func (d *DB) DeleteEventsBefore(ctx context.Context, beforeMillis int64) (int64, error) {
	n, err := d.WriteQ.DeleteEventsBefore(ctx, beforeMillis)
	if err != nil {
		return 0, fmt.Errorf("delete old events: %w", err)
	}
	return n, nil
}

// EventCounts counts the events since weekSince by name and source; Day counts
// those since daySince.
func (d *DB) EventCounts(ctx context.Context, daySince, weekSince int64) ([]EventCount, error) {
	rows, err := d.ReadQ.CountEventsByName(ctx, sqlc.CountEventsByNameParams{DaySince: daySince, WeekSince: weekSince})
	if err != nil {
		return nil, fmt.Errorf("count events: %w", err)
	}
	out := make([]EventCount, len(rows))
	for i, r := range rows {
		out[i] = EventCount{Name: r.Name, Source: r.Source, Day: r.DayCount, Week: r.WeekCount}
	}
	return out, nil
}

// LatestEvents returns the newest events by the time they happened, optionally
// of one name and / or one source ("" = any).
func (d *DB) LatestEvents(ctx context.Context, name, source string, limit int) ([]EventRow, error) {
	var rows []sqlc.ListLatestEventsRow
	var err error
	switch {
	case name != "":
		a, b := source, source
		if source == "" {
			a, b = "client", "server"
		}
		var found []sqlc.ListLatestEventsByNameRow
		found, err = d.ReadQ.ListLatestEventsByName(ctx, sqlc.ListLatestEventsByNameParams{Name: name, SourceA: a, SourceB: b, RowLimit: int64(limit)})
		for _, r := range found {
			rows = append(rows, sqlc.ListLatestEventsRow(r))
		}
	case source != "":
		var found []sqlc.ListLatestEventsBySourceRow
		found, err = d.ReadQ.ListLatestEventsBySource(ctx, sqlc.ListLatestEventsBySourceParams{Source: source, RowLimit: int64(limit)})
		for _, r := range found {
			rows = append(rows, sqlc.ListLatestEventsRow(r))
		}
	default:
		rows, err = d.ReadQ.ListLatestEvents(ctx, int64(limit))
	}
	if err != nil {
		return nil, fmt.Errorf("list latest events: %w", err)
	}
	out := make([]EventRow, len(rows))
	for i, r := range rows {
		out[i] = EventRow{Email: r.Email.String, Event: Event{
			ID: r.ID, InstallationID: r.InstallationID.String, SessionID: r.SessionID.String, Seq: r.Seq.Int64,
			Name: r.Name, Source: r.Source, Properties: r.Properties, OccurredAt: r.OccurredAt, ReceivedAt: r.ReceivedAt,
		}}
	}
	return out, nil
}
