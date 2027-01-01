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
	now := s.clk.Now()
	res := Result{Rejected: []Rejected{}}
	var rows []db.Event
	var sessions []string // every session of the batch, rejected events included
	seen := map[string]bool{}
	for _, in := range batch {
		if !seen[in.SessionID] {
			seen[in.SessionID] = true
			sessions = append(sessions, in.SessionID)
		}
		props, err := clientProperties(in.Name, in.Properties)
		at := in.OccurredAt
		switch {
		case errors.Is(err, errUnknownEvent):
			res.Rejected = append(res.Rejected, Rejected{ID: in.SentID, Reason: ReasonUnknownEvent})
			continue
		case err != nil:
			res.Rejected = append(res.Rejected, Rejected{ID: in.SentID, Reason: ReasonInvalidProperties})
			continue
		case now.Sub(at) > MaxAge:
			res.Rejected = append(res.Rejected, Rejected{ID: in.SentID, Reason: ReasonTooOld})
			continue
		case at.Sub(now) > MaxFuture:
			at = now
		}
		rows = append(rows, db.Event{
			ID: in.ID, InstallationID: installationID, SessionID: in.SessionID, Seq: in.Seq,
			Name: in.Name, Source: SourceClient, Properties: props, OccurredAt: at.UnixMilli(), ReceivedAt: now.UnixMilli(),
		})
	}
	var after []func()
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		if userID != "" {
			ok, err := db.UserExistsTx(ctx, tx, userID)
			if err != nil {
				return err
			}
			if !ok {
				return ErrUnknownUser
			}
		}
		owners := newOwners(tx, installationID, userID)
		for _, row := range rows {
			var err error
			if row.UserID, err = owners.of(ctx, row.SessionID); err != nil {
				return err
			}
			inserted, err := db.InsertEventTx(ctx, tx, row)
			if err != nil {
				return err
			}
			if inserted {
				s.notifyListener(ctx, row.UserID, row.Name)
				done, err := s.handlePushOpened(ctx, tx, row)
				if err != nil {
					return err
				}
				if done != nil {
					after = append(after, done)
				}
				res.Accepted++
			} else {
				res.Duplicates++
			}
		}
		for _, id := range sessions {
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
