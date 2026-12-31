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
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

// Results of an answer (api.md §16.2).
const (
	ResultCorrect    = "correct"
	ResultWrongRetry = "wrong_retry"
	ResultWrong      = "wrong"
)

// Reasons GET /v1/quizzes/random has nothing (api.md §16.1).
const (
	EmptyDailyLimit = "daily_limit"
	EmptyNoQuiz     = "no_quiz"
)

// MaxList is the most quizzes one request returns.
const MaxList = 10

// creditKey is the idempotency key of the credit of one quiz (design.md §13.3).
const creditKey = "quiz:%d"

var (
	// ErrNotFound means there is no such quiz, or it is switched off.
	ErrNotFound = errors.New("quiz: not found")
	// ErrUnknownOption means the option is not one of the quiz.
	ErrUnknownOption = errors.New("quiz: option does not belong to the quiz")
	// ErrAlreadyAnswered refuses another choice on a finished quiz.
	ErrAlreadyAnswered = errors.New("quiz: already answered")
)

// DailyLimitError refuses starting one more quiz today.
type DailyLimitError struct{ ResetsAt time.Time }

func (e *DailyLimitError) Error() string { return "quiz: daily limit reached" }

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

// Option is a name to choose (api.md §16.1).
type Option struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Item is a quiz to play. It must never tell the answer.
type Item struct {
	ID             int64    `json:"id"`
	ImageURL       string   `json:"imageUrl"`
	Options        []Option `json:"options"`
	AttemptsLeft   int      `json:"attemptsLeft"`
	WrongOptionIDs []int64  `json:"wrongOptionIds"`
}

// Daily is the state of today's limit.
type Daily struct {
	Limit    int    `json:"limit"`
	Used     int    `json:"used"`
	ResetsAt string `json:"resetsAt"`
}

// List is the response of GET /v1/quizzes/random.
type List struct {
	Items       []Item  `json:"items"`
	Daily       Daily   `json:"daily"`
	EmptyReason *string `json:"emptyReason"`
}

// Outcome is the response of an answer (api.md §16.2). CorrectOptionID and
// Pokemon are nil while the user may still try.
type Outcome struct {
	Result          string        `json:"result"`
	AttemptsLeft    int           `json:"attemptsLeft"`
	CorrectOptionID *int64        `json:"correctOptionId"`
	Pokemon         *pokemon.Item `json:"pokemon"`
	CreditEarned    int64         `json:"creditEarned"`
	CreditBalance   int64         `json:"creditBalance"`
	Daily           Daily         `json:"daily"`
}

// today is the Vietnam date of now and the moment it ends.
func today(now time.Time) (day string, resetsAt time.Time) {
	y, m, d := now.In(clock.Vietnam).Date()
	return fmt.Sprintf("%04d-%02d-%02d", y, m, d), time.Date(y, m, d+1, 0, 0, 0, 0, clock.Vietnam).UTC()
}

func (s *Service) daily(used int, resetsAt time.Time) Daily {
	return Daily{Limit: s.cfg.DailyLimit, Used: used, ResetsAt: text.ISOTime(resetsAt)}
}

func (s *Service) silhouetteURL(name string) string {
	return s.cfg.ImageBaseURL + "/quiz/" + name
}

// Random returns up to limit quizzes for userID: those they may still retry
// first, then random new ones, no more than what is left of today.
func (s *Service) Random(ctx context.Context, userID string, limit int) (List, error) {
	day, resetsAt := today(s.clk.Now())
	used, err := s.store.QuizAnswersOnDay(ctx, userID, day)
	if err != nil {
		return List{}, err
	}
	rows, err := s.store.OpenQuizzes(ctx, userID, limit)
	if err != nil {
		return List{}, err
	}
	left := max(0, s.cfg.DailyLimit-used)
	retries := 0
	if n := min(limit-len(rows), left); n > 0 {
		fresh, err := s.store.NewQuizzes(ctx, userID, n)
		if err != nil {
			return List{}, err
		}
		if len(fresh) > 0 {
			if retries, err = s.plans.QuizRetries(ctx, userID); err != nil {
				return List{}, fmt.Errorf("quiz retries: %w", err)
			}
			rows = append(rows, fresh...)
		}
	}
	out := List{Items: make([]Item, 0, len(rows)), Daily: s.daily(used, resetsAt)}
	for _, r := range rows {
		options, err := s.store.QuizOptions(ctx, r.ID)
		if err != nil {
			return List{}, err
		}
		item := Item{
			ID: r.ID, ImageURL: s.silhouetteURL(r.Silhouette), Options: make([]Option, len(options)),
			AttemptsLeft: 1 + retries, WrongOptionIDs: []int64{},
		}
		for i, o := range options {
			item.Options[i] = Option{ID: o.ID, Name: o.Name} // never o.Correct
		}
		if r.Attempts > 0 { // answered wrong before: everything tried is wrong
			item.AttemptsLeft = r.Attempts - len(r.Tried)
			item.WrongOptionIDs = r.Tried
		}
		out.Items = append(out.Items, item)
	}
	if len(out.Items) == 0 {
		reason := EmptyNoQuiz
		if left == 0 {
			reason = EmptyDailyLimit
		}
		out.EmptyReason = &reason
	}
	return out, nil
}

// Answer scores one choice. The answer, its credit and its quiz_answered event
// are written together. A choice already sent reads its result again: nothing
// is written and nothing is paid. The client of ctx (httpx.WithClient) goes
// into the event.
func (s *Service) Answer(ctx context.Context, userID string, quizID, optionID int64) (Outcome, error) {
	now := s.clk.Now()
	day, resetsAt := today(now)
	var (
		out       Outcome
		pokemonID int64
		correctID int64
	)
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		q, ok, err := db.QuizTx(ctx, tx, quizID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		a, answered, err := db.QuizAnswerTx(ctx, tx, userID, quizID)
		if err != nil {
			return err
		}
		finished := answered && a.Result != ResultWrongRetry
		// The last choice of a finished quiz: its result can always be read
		// again, even after the quiz was switched off.
		repeatsLast := finished && len(a.Tried) > 0 && a.Tried[len(a.Tried)-1] == optionID
		if !q.Enabled && !repeatsLast {
			return ErrNotFound
		}
		options, err := db.QuizOptionsTx(ctx, tx, quizID)
		if err != nil {
			return err
		}
		right := false
		known := false
		for _, o := range options {
			if o.Correct {
				correctID = o.ID
			}
			if o.ID == optionID {
				known, right = true, o.Correct
			}
		}
		if !known {
			return ErrUnknownOption
		}
		// Opens the account (with its gift) and refuses a deleted user.
		account, err := s.credits.EnsureAccount(ctx, tx, userID)
		if err != nil {
			return err
		}
		pokemonID = q.PokemonID
		out = Outcome{CreditBalance: account.Balance}

		switch {
		case repeatsLast:
			out.Result, out.CreditEarned = a.Result, a.Credit
		case finished:
			return ErrAlreadyAnswered
		case answered && slices.Contains(a.Tried, optionID): // a resend while still open
			out.Result, out.AttemptsLeft = ResultWrongRetry, a.Attempts-len(a.Tried)
		default:
			if !answered {
				used, err := db.CountQuizAnswersOnDayTx(ctx, tx, userID, day)
				if err != nil {
					return err
				}
				if used >= s.cfg.DailyLimit {
					return &DailyLimitError{ResetsAt: resetsAt}
				}
				// The plan of this moment fixes the choices of this quiz.
				retries, err := s.plans.QuizRetriesTx(ctx, tx, userID)
				if err != nil {
					return fmt.Errorf("quiz retries: %w", err)
				}
				a = db.QuizAnswer{Attempts: 1 + max(0, retries), Day: day}
			}
			if err := s.score(ctx, tx, userID, quizID, optionID, right, &a, &out); err != nil {
				return err
			}
			if answered {
				err = db.UpdateQuizAnswerTx(ctx, tx, userID, quizID, a, now.UnixMilli())
			} else {
				err = db.InsertQuizAnswerTx(ctx, tx, userID, quizID, a, now.UnixMilli())
			}
			if err != nil {
				return err
			}
		}
		used, err := db.CountQuizAnswersOnDayTx(ctx, tx, userID, day)
		if err != nil {
			return err
		}
		out.Daily = s.daily(used, resetsAt)
		return nil
	})
	if err != nil {
		return Outcome{}, fmt.Errorf("answer quiz: %w", err)
	}
	if out.Result != ResultWrongRetry {
		out.CorrectOptionID = &correctID
		if out.Pokemon, err = s.pokemonItem(ctx, pokemonID); err != nil {
			return Outcome{}, err
		}
	}
	return out, nil
}

// score applies a new choice to a and out, pays it and records it, in tx.
func (s *Service) score(ctx context.Context, tx *sql.Tx, userID string, quizID, optionID int64, right bool, a *db.QuizAnswer, out *Outcome) error {
	a.Tried = append(a.Tried, optionID)
	left := max(0, a.Attempts-len(a.Tried))
	var amount int64
	reason := credit.ReasonQuizCorrect
	switch {
	case right:
		a.Result, amount, left = ResultCorrect, s.cfg.Credit, 0
		if len(a.Tried) > 1 {
			amount, reason = s.cfg.RetryCredit, credit.ReasonQuizRetryCorrect
		}
	case left > 0:
		a.Result = ResultWrongRetry
	default:
		a.Result = ResultWrong
	}
	out.Result, out.AttemptsLeft = a.Result, left
	if amount > 0 { // the ledger has no entry of 0
		res, err := s.credits.Apply(ctx, tx, credit.Change{UserID: userID, Amount: amount, Reason: reason, Key: fmt.Sprintf(creditKey, quizID)})
		if err != nil {
			return fmt.Errorf("pay quiz: %w", err)
		}
		if !res.Duplicate {
			a.Credit, out.CreditEarned, out.CreditBalance = amount, amount, res.Entry.BalanceAfter
		}
	}
	c := httpx.ClientFrom(ctx)
	return s.recorder.Record(ctx, tx, events.Event{
		Name: events.QuizAnswered, UserID: userID, InstallationID: c.InstallationID, SessionID: c.SessionID,
		Properties: map[string]any{"result": a.Result, "credit": out.CreditEarned},
	})
}

// pokemonItem is the answer as the Pokémon list shows it.
func (s *Service) pokemonItem(ctx context.Context, id int64) (*pokemon.Item, error) {
	rec, ok, err := s.store.FindPokemon(ctx, id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("quiz answer: pokemon %d is not in the catalog", id)
	}
	item := &pokemon.Item{ID: rec.ID, Name: rec.Name}
	item.ImageURL, item.ThumbnailURL = pokemon.ImageURLs(s.cfg.ImageBaseURL, rec.ID, rec.ImageStatus)
	if json.Unmarshal([]byte(rec.Types), &item.Types) != nil || item.Types == nil {
		item.Types = []string{}
	}
	return item, nil
}
