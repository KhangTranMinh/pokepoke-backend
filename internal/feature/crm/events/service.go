package events

// Phần chung. service_record.go: sự kiện server ghi; service_ingest.go: sự kiện app gửi; owners.go: sự kiện thuộc về
// user nào.

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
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

// ErrUnknownUser is an access token that is still valid for an account that is gone.
var ErrUnknownUser = errors.New("events: unknown user")

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	DeleteEventsBefore(ctx context.Context, beforeMillis int64) (int64, error)
	EventCounts(ctx context.Context, daySince, weekSince int64) ([]db.EventCount, error)
	LatestEvents(ctx context.Context, name, source string, limit int) ([]db.EventRow, error)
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

// CleanupExpired deletes events older than Retention (the daily cleanup job).
func (s *Service) CleanupExpired(ctx context.Context) (int64, error) {
	return s.store.DeleteEventsBefore(ctx, s.clk.Now().Add(-Retention).UnixMilli())
}
