package quiz

// Chấm một câu trả lời. Ghi câu trả lời, cộng credit và ghi sự kiện nằm trong một transaction.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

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
