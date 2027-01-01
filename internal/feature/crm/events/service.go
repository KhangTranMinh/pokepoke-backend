package events

// Luật gắn user (api.md §15.1), áp cho cả sự kiện app gửi và sự kiện server ghi:
//   - biết user (Bearer / hành động của user) -> gắn vào sự kiện, và vào các sự kiện CHƯA có user của cùng
//     phiên sử dụng + cùng bản cài;
//   - không biết -> lấy user mà phiên + bản cài đó đã thuộc về (nếu có đúng một);
//   - user đã gắn không bao giờ bị đổi.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Limits of api.md §15.
const (
	// MaxBatch is the most events one request may carry.
	MaxBatch = 30
	// MaxAge: an older event is rejected as too_old.
	MaxAge = 7 * 24 * time.Hour
	// MaxFuture is how far ahead of the server an event's time may be before
	// the time of receipt replaces it.
	MaxFuture = 5 * time.Minute
	// Retention is how long events are kept.
	Retention = 90 * 24 * time.Hour
)

// Reasons of a rejected event.
const (
	ReasonUnknownEvent      = "unknown_event"
	ReasonInvalidProperties = "invalid_properties"
	ReasonTooOld            = "too_old"
)

// ErrUnknownUser is an access token that is still valid for an account that is gone.
var ErrUnknownUser = errors.New("events: unknown user")

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	DeleteEventsBefore(ctx context.Context, beforeMillis int64) (int64, error)
}

// Service records events.
type Service struct {
	store      Store
	clk        clock.Clock
	listener   func(ctx context.Context, userID, name string)
	pushOpened PushOpenedHandler
}

// NewService builds the service.
func NewService(store Store, clk clock.Clock) *Service { return &Service{store: store, clk: clk} }

// Listen calls f for every event of a known user, with the context of whoever
// recorded it. f runs inside the transaction of Record: it must not use the
// database. Set it before serving.
func (s *Service) Listen(f func(ctx context.Context, userID, name string)) { s.listener = f }

func (s *Service) notifyListener(ctx context.Context, userID, name string) {
	if s.listener != nil && userID != "" {
		s.listener(ctx, userID, name)
	}
}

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

// PushOpenedHandler is told that userID opened the CRM push messageID, inside
// the transaction that stores the event. The returned function runs after it.
type PushOpenedHandler func(ctx context.Context, tx *sql.Tx, userID, messageID string) (func(), error)

// OnPushOpened sets the handler; call it before serving.
func (s *Service) OnPushOpened(h PushOpenedHandler) { s.pushOpened = h }

func (s *Service) handlePushOpened(ctx context.Context, tx *sql.Tx, e db.Event) (func(), error) {
	if s.pushOpened == nil || e.Name != PushOpened || e.UserID == "" {
		return nil, nil
	}
	var props struct {
		MessageID string `json:"messageId"`
	}
	if err := json.Unmarshal([]byte(e.Properties), &props); err != nil || props.MessageID == "" {
		return nil, nil // the push of a topic
	}
	return s.pushOpened(ctx, tx, e.UserID, props.MessageID)
}

// CleanupExpired deletes events older than Retention (the daily cleanup job).
func (s *Service) CleanupExpired(ctx context.Context) (int64, error) {
	return s.store.DeleteEventsBefore(ctx, s.clk.Now().Add(-Retention).UnixMilli())
}

// owners answers whom the events of a session belong to, inside one transaction.
type owners struct {
	tx             *sql.Tx
	installationID string
	userID         string // the caller, "" = anonymous
	cache          map[string]string
}

func newOwners(tx *sql.Tx, installationID, userID string) *owners {
	return &owners{tx: tx, installationID: installationID, userID: userID, cache: map[string]string{}}
}

// of is the user of a new event of sessionID: the caller, else the user the
// session of this installation already belongs to.
func (o *owners) of(ctx context.Context, sessionID string) (string, error) {
	if o.userID != "" || o.installationID == "" || sessionID == "" {
		return o.userID, nil
	}
	if u, ok := o.cache[sessionID]; ok {
		return u, nil
	}
	u, err := db.SessionEventUserTx(ctx, o.tx, o.installationID, sessionID)
	if err != nil {
		return "", err
	}
	o.cache[sessionID] = u
	return u, nil
}

// attribute gives the caller to the events of sessionID that have no user.
func (o *owners) attribute(ctx context.Context, sessionID string) error {
	if o.userID == "" || o.installationID == "" || sessionID == "" {
		return nil
	}
	_, err := db.AttributeSessionEventsTx(ctx, o.tx, o.userID, o.installationID, sessionID)
	return err
}
