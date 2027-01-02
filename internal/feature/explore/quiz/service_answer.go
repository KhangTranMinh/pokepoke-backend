package quiz

// Chấm một câu trả lời. Ghi câu trả lời, cộng credit và ghi sự kiện nằm trong một transaction.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Results of an answer (api.md §16.2).
const (
	ResultCorrect    = "correct"
	ResultWrongRetry = "wrong_retry"
	ResultWrong      = "wrong"
)

// creditKey is the idempotency key of the credit of one quiz (design.md §13.3).
const creditKey = "quiz:%d"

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

// attempt is one choice a user sent.
type attempt struct {
	userID           string
	quizID, optionID int64
	now              time.Time
	day              string    // Vietnam date of now
	resetsAt         time.Time // end of day
}

// Answer scores one choice. The answer, its credit and its quiz_answered event
// are written together. A choice already sent reads its result again: nothing
// is written and nothing is paid. The client of ctx (httpx.WithClient) goes
// into the event.
func (s *Service) Answer(ctx context.Context, userID string, quizID, optionID int64) (Outcome, error) {
	t := attempt{userID: userID, quizID: quizID, optionID: optionID, now: s.clk.Now()}
	t.day, t.resetsAt = today(t.now)
	var (
		out                  Outcome
		pokemonID, correctID int64
	)
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		out, pokemonID, correctID, err = s.answerTx(ctx, tx, t)
		return err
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

// answerTx decides whether t is a new choice or one sent again, and returns its
// outcome with the answer of the quiz.
func (s *Service) answerTx(ctx context.Context, tx *sql.Tx, t attempt) (out Outcome, pokemonID, correctID int64, err error) {
	q, ok, err := db.QuizTx(ctx, tx, t.quizID)
	if err != nil {
		return out, 0, 0, err
	}
	if !ok {
		return out, 0, 0, ErrNotFound
	}
	a, answered, err := db.QuizAnswerTx(ctx, tx, t.userID, t.quizID)
	if err != nil {
		return out, 0, 0, err
	}
	finished := answered && a.Result != ResultWrongRetry
	// The last choice of a finished quiz: its result can always be read
	// again, even after the quiz was switched off.
	repeatsLast := finished && len(a.Tried) > 0 && a.Tried[len(a.Tried)-1] == t.optionID
	if !q.Enabled && !repeatsLast {
		return out, 0, 0, ErrNotFound
	}
	options, err := db.QuizOptionsTx(ctx, tx, t.quizID)
	if err != nil {
		return out, 0, 0, err
	}
	right, correctID, err := checkOption(options, t.optionID)
	if err != nil {
		return out, 0, 0, err
	}
	// Opens the account (with its gift) and refuses a deleted user.
	account, err := s.credits.EnsureAccount(ctx, tx, t.userID)
	if err != nil {
		return out, 0, 0, err
	}
	out.CreditBalance = account.Balance

	switch {
	case repeatsLast:
		out.Result, out.CreditEarned = a.Result, a.Credit
	case finished:
		return out, 0, 0, ErrAlreadyAnswered
	case answered && slices.Contains(a.Tried, t.optionID): // a resend while still open
		out.Result, out.AttemptsLeft = ResultWrongRetry, a.Attempts-len(a.Tried)
	default:
		if err := s.newChoice(ctx, tx, t, right, a, answered, &out); err != nil {
			return out, 0, 0, err
		}
	}
	used, err := db.CountQuizAnswersOnDayTx(ctx, tx, t.userID, t.day)
	if err != nil {
		return out, 0, 0, err
	}
	out.Daily = s.daily(used, t.resetsAt)
	return out, q.PokemonID, correctID, nil
}

// checkOption tells whether optionID is the right option, and which one is.
func checkOption(options []db.QuizOption, optionID int64) (right bool, correctID int64, err error) {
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
		return false, 0, ErrUnknownOption
	}
	return right, correctID, nil
}

// newChoice scores and stores a choice that was not sent before. a is the
// answer so far; answered is false for the first choice of the quiz.
func (s *Service) newChoice(ctx context.Context, tx *sql.Tx, t attempt, right bool, a db.QuizAnswer, answered bool, out *Outcome) error {
	if !answered {
		var err error
		if a, err = s.startAnswer(ctx, tx, t); err != nil {
			return err
		}
	}
	if err := s.score(ctx, tx, t.userID, t.quizID, t.optionID, right, &a, out); err != nil {
		return err
	}
	if answered {
		return db.UpdateQuizAnswerTx(ctx, tx, t.userID, t.quizID, a, t.now.UnixMilli())
	}
	return db.InsertQuizAnswerTx(ctx, tx, t.userID, t.quizID, a, t.now.UnixMilli())
}

// startAnswer begins a quiz, which counts towards the limit of the day.
func (s *Service) startAnswer(ctx context.Context, tx *sql.Tx, t attempt) (db.QuizAnswer, error) {
	used, err := db.CountQuizAnswersOnDayTx(ctx, tx, t.userID, t.day)
	if err != nil {
		return db.QuizAnswer{}, err
	}
	if used >= s.cfg.DailyLimit {
		return db.QuizAnswer{}, &DailyLimitError{ResetsAt: t.resetsAt}
	}
	// The plan of this moment fixes the choices of this quiz.
	retries, err := s.plans.QuizRetriesTx(ctx, tx, t.userID)
	if err != nil {
		return db.QuizAnswer{}, fmt.Errorf("quiz retries: %w", err)
	}
	return db.QuizAnswer{Attempts: 1 + max(0, retries), Day: t.day}, nil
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
