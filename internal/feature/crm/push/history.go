package push

// Lịch sử gửi push theo topic, cho /admin.

import (
	"context"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// HistoryStore is the persistence of History (implemented by *db.DB).
type HistoryStore interface {
	LastPushSends(ctx context.Context) (map[string]db.LastPushSend, error)
	PushCountsSince(ctx context.Context, sinceMillis int64) (db.PushCounts, error)
	ListPushSends(ctx context.Context, topic, status string, limit, offset int) ([]db.PushSendRow, int64, error)
}

// History reads what the topic jobs have sent.
type History struct {
	store HistoryStore
	clk   clock.Clock
}

// NewHistory builds the history.
func NewHistory(store HistoryStore, clk clock.Clock) *History {
	return &History{store: store, clk: clk}
}

// Last is the newest send of every topic that has any, by topic.
func (h *History) Last(ctx context.Context) (map[string]db.LastPushSend, error) {
	return h.store.LastPushSends(ctx)
}

// Counts counts the sends of the last d by outcome.
func (h *History) Counts(ctx context.Context, d time.Duration) (db.PushCounts, error) {
	return h.store.PushCountsSince(ctx, h.clk.Now().Add(-d).UnixMilli())
}

// List is one page of the sends, newest first, and how many there are. Empty
// topic / status mean any.
func (h *History) List(ctx context.Context, topic, status string, limit, offset int) ([]db.PushSendRow, int64, error) {
	return h.store.ListPushSends(ctx, topic, status, limit, offset)
}
