package chatbot

import (
	"context"
	"database/sql"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const (
	// ReplyTTL is how long a message sent again reads its first answer.
	ReplyTTL = 24 * time.Hour
	// MaxTextRunes is the longest question, after trimming (api.md §17.2).
	MaxTextRunes = maxTextRunes
)

// Actions a reply may offer (api.md §17.2).
const (
	ActionOpenQuiz  = "open_quiz"
	ActionOpenTopup = "open_topup"
)

// creditKey is the idempotency key of the credit of one message (design.md §13.3).
const creditKey = "chatbot:"

const insufficientText = "Bạn đã hết credit"

// Credits is the ledger (implemented by *credit.Service).
type Credits interface {
	Balance(ctx context.Context, userID string) (db.CreditAccount, error)
	EnsureAccount(ctx context.Context, tx *sql.Tx, userID string) (db.CreditAccount, error)
	Apply(ctx context.Context, tx *sql.Tx, c credit.Change) (credit.Result, error)
}

// Recorder writes server events (implemented by *events.Service).
type Recorder interface {
	Record(ctx context.Context, tx *sql.Tx, e events.Event) error
}

// ReplyStore is the persistence of the service (implemented by *db.DB).
type ReplyStore interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	ChatbotReply(ctx context.Context, userID, messageID string, after int64) (string, bool, error)
	DeleteChatbotReplies(ctx context.Context, beforeMillis int64) (int64, error)
	ListFavourites(ctx context.Context, userID string) ([]db.FavouriteRow, error)
	ChatbotIntentCounts(ctx context.Context, daySince, weekSince int64) ([]db.ChatbotIntentCount, error)
}

// Service is the chatbot behind /v1/chatbot.
type Service struct {
	engine   *Engine
	store    ReplyStore
	credits  Credits
	recorder Recorder
	cost     int64 // CHATBOT_CREDIT_COST
	clk      clock.Clock
}

// NewService builds the service; cost is the credit of one answered question.
func NewService(engine *Engine, store ReplyStore, credits Credits, recorder Recorder, cost int64, clk clock.Clock) *Service {
	return &Service{engine: engine, store: store, credits: credits, recorder: recorder, cost: cost, clk: clk}
}

// CleanupExpired deletes the answers older than ReplyTTL (the daily cleanup job).
func (s *Service) CleanupExpired(ctx context.Context) (int64, error) {
	return s.store.DeleteChatbotReplies(ctx, s.clk.Now().Add(-ReplyTTL).UnixMilli())
}
