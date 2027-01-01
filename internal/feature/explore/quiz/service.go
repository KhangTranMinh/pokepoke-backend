// Package quiz is "guess the Pokémon from its silhouette" (docs/api.md §16):
// drawing silhouettes, serving unanswered quizzes and scoring answers.
package quiz

// Ba luật giữ cho quiz không bị ăn gian:
//   - Trước khi trả lời xong, không gì gửi cho app nói được đáp án: tên file bóng đen ngẫu nhiên, các lựa chọn
//     được trộn lúc tạo quiz nên thứ tự và id không nói gì.
//   - Mỗi (user, quiz) có đúng một dòng trong quiz_answers. Trả lời, cộng credit và ghi sự kiện nằm trong một
//     transaction: hoặc cả ba, hoặc không gì cả.
//   - Gửi lại lựa chọn đã gửi chỉ đọc lại kết quả, không ghi gì.

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"sync"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

var (
	// ErrNotFound means there is no such quiz, or it is switched off.
	ErrNotFound = errors.New("quiz: not found")
	// ErrUnknownOption means the option is not one of the quiz.
	ErrUnknownOption = errors.New("quiz: option does not belong to the quiz")
	// ErrAlreadyAnswered refuses another choice on a finished quiz.
	ErrAlreadyAnswered = errors.New("quiz: already answered")
)

// Entitlements says what the user's plan adds (implemented by
// *payment.Service).
type Entitlements interface {
	// QuizRetries is the number of extra choices of a quiz the user would
	// start now; only for showing it.
	QuizRetries(ctx context.Context, userID string) (int, error)
	// QuizRetriesTx is what a quiz started in tx gets.
	QuizRetriesTx(ctx context.Context, tx *sql.Tx, userID string) (int, error)
}

// NoEntitlements gives nothing extra.
type NoEntitlements struct{}

// QuizRetries returns 0.
func (NoEntitlements) QuizRetries(context.Context, string) (int, error) { return 0, nil }

// QuizRetriesTx returns 0.
func (NoEntitlements) QuizRetriesTx(context.Context, *sql.Tx, string) (int, error) { return 0, nil }

// Credits is the ledger (implemented by *credit.Service).
type Credits interface {
	EnsureAccount(ctx context.Context, tx *sql.Tx, userID string) (db.CreditAccount, error)
	Apply(ctx context.Context, tx *sql.Tx, c credit.Change) (credit.Result, error)
}

// Recorder writes server events (implemented by *events.Service).
type Recorder interface {
	Record(ctx context.Context, tx *sql.Tx, e events.Event) error
}

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	FindPokemon(ctx context.Context, id int64) (db.PokemonRecord, bool, error)
	FindPokemonByName(ctx context.Context, name string) (db.PokemonRecord, bool, error)
	SetImageStatus(ctx context.Context, id int64, status string) error
	Quiz(ctx context.Context, id int64) (db.Quiz, bool, error)
	QuizOptions(ctx context.Context, quizID int64) ([]db.QuizOption, error)
	OpenQuizzes(ctx context.Context, userID string, limit int) ([]db.ListedQuiz, error)
	NewQuizzes(ctx context.Context, userID string, limit int) ([]db.ListedQuiz, error)
	QuizAnswersOnDay(ctx context.Context, userID, day string) (int, error)
	SetQuizEnabled(ctx context.Context, id int64, enabled bool, nowMillis int64) (bool, error)
	QuizzesWithStats(ctx context.Context, beforeID int64, state string, limit int) ([]db.QuizStats, error)
	QuizCandidates(ctx context.Context) ([]db.QuizCandidate, error)
	QuizSilhouettes(ctx context.Context) ([]db.QuizSilhouette, error)
}

// Config are the numbers of the game (design.md §13.4).
type Config struct {
	DailyLimit          int   // QUIZ_DAILY_LIMIT
	Credit, RetryCredit int64 // QUIZ_CREDIT, QUIZ_RETRY_CREDIT
	ImageBaseURL        string
}

// Service implements the quiz.
type Service struct {
	store    Store
	credits  Credits
	recorder Recorder
	plans    Entitlements
	files    Files // nil when the image cache is off: no quiz can be created
	cfg      Config
	clk      clock.Clock
	log      *slog.Logger
	bulk     sync.Mutex // one bulk creation at a time, so two cannot pick the same Pokémon
}

// NewService builds the service.
func NewService(store Store, credits Credits, recorder Recorder, plans Entitlements, files Files, cfg Config, clk clock.Clock, log *slog.Logger) *Service {
	cfg.ImageBaseURL = strings.TrimRight(cfg.ImageBaseURL, "/")
	return &Service{store: store, credits: credits, recorder: recorder, plans: plans, files: files, cfg: cfg, clk: clk, log: log}
}
