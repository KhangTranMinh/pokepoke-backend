package events

// Sự kiện app gửi lên: POST /v1/events.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Reasons of a rejected event.
const (
	ReasonUnknownEvent      = "unknown_event"
	ReasonInvalidProperties = "invalid_properties"
	ReasonTooOld            = "too_old"
)

// Incoming is one event of a batch whose envelope the handler already checked.
type Incoming struct {
	ID         string // lower case UUID
	SentID     string // as sent, echoed when rejected
	Name       string
	SessionID  string // lower case UUID
	Seq        int64
	OccurredAt time.Time
	Properties []byte // raw JSON, may be empty
}

// Rejected is an event that was not stored.
type Rejected struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// Result is the response of POST /v1/events.
type Result struct {
	Accepted   int        `json:"accepted"`
	Duplicates int        `json:"duplicates"`
	Rejected   []Rejected `json:"rejected"`
}

// Ingest stores a batch of one installation in one transaction. userID is the
// signed-in user, "" without a token.
func (s *Service) Ingest(ctx context.Context, userID, installationID string, batch []Incoming) (Result, error) {
	rows, rejected := checkBatch(installationID, batch, s.clk.Now())
	res := Result{Rejected: rejected}
	var after []func()
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := checkUser(ctx, tx, userID); err != nil {
			return err
		}
		owners := newOwners(tx, installationID, userID)
		for _, row := range rows {
			inserted, done, err := s.storeEvent(ctx, tx, owners, row)
			if err != nil {
				return err
			}
			if done != nil {
				after = append(after, done)
			}
			if inserted {
				res.Accepted++
			} else {
				res.Duplicates++
			}
		}
		// Every session of the batch, rejected events included.
		for _, id := range sessionsOf(batch) {
			if err := owners.attribute(ctx, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Result{}, fmt.Errorf("store events: %w", err)
	}
	for _, f := range after {
		f()
	}
	return res, nil
}

// checkBatch splits a batch into the events to store and the rejected ones.
func checkBatch(installationID string, batch []Incoming, now time.Time) ([]db.Event, []Rejected) {
	var rows []db.Event
	rejected := []Rejected{} // never null in the JSON
	for _, in := range batch {
		props, err := clientProperties(in.Name, in.Properties)
		if reason := rejectReason(err, now.Sub(in.OccurredAt)); reason != "" {
			rejected = append(rejected, Rejected{ID: in.SentID, Reason: reason})
			continue
		}
		at := in.OccurredAt
		if at.Sub(now) > MaxFuture {
			at = now
		}
		rows = append(rows, db.Event{
			ID: in.ID, InstallationID: installationID, SessionID: in.SessionID, Seq: in.Seq,
			Name: in.Name, Source: SourceClient, Properties: props, OccurredAt: at.UnixMilli(), ReceivedAt: now.UnixMilli(),
		})
	}
	return rows, rejected
}

// rejectReason is why an event is not stored, "" when it is. err is the answer
// of clientProperties.
func rejectReason(err error, age time.Duration) string {
	switch {
	case errors.Is(err, errUnknownEvent):
		return ReasonUnknownEvent
	case err != nil:
		return ReasonInvalidProperties
	case age > MaxAge:
		return ReasonTooOld
	}
	return ""
}

// sessionsOf lists the sessions of a batch once each, in order.
func sessionsOf(batch []Incoming) []string {
	var out []string
	seen := map[string]bool{}
	for _, in := range batch {
		if !seen[in.SessionID] {
			seen[in.SessionID] = true
			out = append(out, in.SessionID)
		}
	}
	return out
}

// checkUser refuses a token of an account that is gone; "" is anonymous.
func checkUser(ctx context.Context, tx *sql.Tx, userID string) error {
	if userID == "" {
		return nil
	}
	ok, err := db.UserExistsTx(ctx, tx, userID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrUnknownUser
	}
	return nil
}

// storeEvent writes one event, false when it was stored before. done, when not
// nil, has to run after the transaction.
func (s *Service) storeEvent(ctx context.Context, tx *sql.Tx, owners *owners, row db.Event) (inserted bool, done func(), err error) {
	if row.UserID, err = owners.of(ctx, row.SessionID); err != nil {
		return false, nil, err
	}
	if inserted, err = db.InsertEventTx(ctx, tx, row); err != nil || !inserted {
		return false, nil, err
	}
	s.notifyListener(ctx, row.UserID, row.Name)
	done, err = s.handlePushOpened(ctx, tx, row)
	return true, done, err
}
