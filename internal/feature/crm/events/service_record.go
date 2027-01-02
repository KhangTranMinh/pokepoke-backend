package events

// Sự kiện do server ghi, trong transaction của hành động sinh ra nó.

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Event is what server code records.
type Event struct {
	Name           string
	UserID         string // "" = not signed in
	InstallationID string // "" = unknown
	SessionID      string // usage session; "" = unknown, or the user opted out of tracking
	Properties     map[string]any
}

// Record writes a server event in tx, the transaction of the action it
// describes. The event_tracking flag does not apply: it is a switch of the apps'
// endpoint. An undeclared name or property is an error (a bug in the caller).
func (s *Service) Record(ctx context.Context, tx *sql.Tx, e Event) error {
	props, err := recordedProperties(e.Name, e.Properties)
	if err != nil {
		return fmt.Errorf("record %q: %w", e.Name, err)
	}
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("generate event id: %w", err)
	}
	now := s.clk.Now().UnixMilli()
	owners := newOwners(tx, e.InstallationID, e.UserID)
	owner, err := owners.of(ctx, e.SessionID)
	if err != nil {
		return err
	}
	if _, err := db.InsertEventTx(ctx, tx, db.Event{
		ID: id.String(), UserID: owner, InstallationID: e.InstallationID, SessionID: e.SessionID,
		Name: e.Name, Source: SourceServer, Properties: props, OccurredAt: now, ReceivedAt: now,
	}); err != nil {
		return err
	}
	s.notifyListener(ctx, owner, e.Name)
	return owners.attribute(ctx, e.SessionID)
}

// UserRegistered records user_registered for the client of ctx (auth.ActivityLog).
func (s *Service) UserRegistered(ctx context.Context, tx *sql.Tx, userID string) error {
	return s.recordAccount(ctx, tx, UserRegistered, userID)
}

// LoggedIn records logged_in for the client of ctx (auth.ActivityLog).
func (s *Service) LoggedIn(ctx context.Context, tx *sql.Tx, userID string) error {
	return s.recordAccount(ctx, tx, LoggedIn, userID)
}

func (s *Service) recordAccount(ctx context.Context, tx *sql.Tx, name, userID string) error {
	c := httpx.ClientFrom(ctx)
	return s.Record(ctx, tx, Event{Name: name, UserID: userID, InstallationID: c.InstallationID, SessionID: c.SessionID})
}
