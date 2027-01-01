package db

// Quiz (docs/api.md §16). Danh sách đọc qua pool đọc; mọi thao tác trả lời / tạo quiz nhận *sql.Tx của người
// gọi (xem InTx). Luật nghiệp vụ ở internal/feature/explore/quiz.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Quiz is one quiz. PokemonID is the answer.
type Quiz struct {
	ID         int64
	PokemonID  int64
	Silhouette string // file name in IMAGE_DIR/quiz/
	Enabled    bool
	CreatedAt  int64 // epoch millis
	UpdatedAt  int64 // epoch millis; CreatedAt until it is first switched
}

// States of a quiz for the operator.
const (
	QuizOn  = "on"
	QuizOff = "off"
	QuizNew = "new" // off and never switched: waiting for review
)

// State is QuizOn, QuizOff or QuizNew.
func (q Quiz) State() string {
	switch {
	case q.Enabled:
		return QuizOn
	case q.UpdatedAt == q.CreatedAt:
		return QuizNew
	}
	return QuizOff
}

// QuizCandidate is a listed Pokémon as the operator picks it for a quiz.
type QuizCandidate struct {
	ID          int64
	Name        string
	Types       string // JSON array text
	ImageStatus string
	Taken       bool // has a quiz that is on or waiting for review
}

// QuizOption is one of the names offered.
type QuizOption struct {
	ID      int64
	Name    string
	Correct bool
}

// QuizAnswer is what one user did with one quiz.
type QuizAnswer struct {
	Tried    []int64 // option ids, in the order chosen
	Attempts int     // choices granted at the first answer
	Result   string
	Credit   int64
	Day      string // Vietnam date of the first answer
}

// ListedQuiz is a quiz as a player gets it: nothing that tells the answer.
type ListedQuiz struct {
	ID         int64
	Silhouette string
	Tried      []int64 // empty = not answered yet
	Attempts   int     // 0 = not answered yet
}

// QuizStats is a quiz with its answers counted, for the operator.
type QuizStats struct {
	Quiz
	PokemonName       string
	Answered, Correct int64
}

// QuizSilhouette is what is needed to draw a missing silhouette again.
type QuizSilhouette struct {
	QuizID, PokemonID int64
	Silhouette        string
	ImageStatus       string // of the Pokémon's artwork
}

func decodeTried(raw string) ([]int64, error) {
	var ids []int64
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, fmt.Errorf("decode tried options: %w", err)
	}
	return ids, nil
}

func encodeTried(ids []int64) (string, error) {
	b, err := json.Marshal(ids)
	if err != nil {
		return "", fmt.Errorf("encode tried options: %w", err)
	}
	return string(b), nil
}

func quizOptions(ctx context.Context, q *sqlc.Queries, quizID int64) ([]QuizOption, error) {
	rows, err := q.ListQuizOptions(ctx, quizID)
	if err != nil {
		return nil, fmt.Errorf("list quiz options: %w", err)
	}
	out := make([]QuizOption, len(rows))
	for i, r := range rows {
		out[i] = QuizOption{ID: r.ID, Name: r.Name, Correct: r.Correct != 0}
	}
	return out, nil
}

func quiz(ctx context.Context, q *sqlc.Queries, id int64) (Quiz, bool, error) {
	r, err := q.GetQuiz(ctx, id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Quiz{}, false, nil
	case err != nil:
		return Quiz{}, false, fmt.Errorf("get quiz: %w", err)
	}
	return Quiz{ID: r.ID, PokemonID: r.PokemonID, Silhouette: r.Silhouette, Enabled: r.Enabled != 0, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}, true, nil
}

// Quiz reads one quiz; false when there is none.
func (d *DB) Quiz(ctx context.Context, id int64) (Quiz, bool, error) { return quiz(ctx, d.ReadQ, id) }

// QuizOptions returns the options of a quiz by id.
func (d *DB) QuizOptions(ctx context.Context, quizID int64) ([]QuizOption, error) {
	return quizOptions(ctx, d.ReadQ, quizID)
}

// OpenQuizzes returns up to limit enabled quizzes userID may still retry.
func (d *DB) OpenQuizzes(ctx context.Context, userID string, limit int) ([]ListedQuiz, error) {
	rows, err := d.ReadQ.ListOpenQuizzes(ctx, sqlc.ListOpenQuizzesParams{UserID: userID, RowLimit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("list open quizzes: %w", err)
	}
	out := make([]ListedQuiz, len(rows))
	for i, r := range rows {
		tried, err := decodeTried(r.Tried)
		if err != nil {
			return nil, err
		}
		out[i] = ListedQuiz{ID: r.ID, Silhouette: r.Silhouette, Tried: tried, Attempts: int(r.Attempts)}
	}
	return out, nil
}

// NewQuizzes returns up to limit random enabled quizzes userID never answered.
func (d *DB) NewQuizzes(ctx context.Context, userID string, limit int) ([]ListedQuiz, error) {
	rows, err := d.ReadQ.ListNewQuizzes(ctx, sqlc.ListNewQuizzesParams{UserID: userID, RowLimit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("list new quizzes: %w", err)
	}
	out := make([]ListedQuiz, len(rows))
	for i, r := range rows {
		out[i] = ListedQuiz{ID: r.ID, Silhouette: r.Silhouette}
	}
	return out, nil
}

// QuizAnswersOnDay counts the quizzes userID started on the Vietnam date day.
func (d *DB) QuizAnswersOnDay(ctx context.Context, userID, day string) (int, error) {
	n, err := d.ReadQ.CountQuizAnswersOnDay(ctx, sqlc.CountQuizAnswersOnDayParams{UserID: userID, Day: day})
	if err != nil {
		return 0, fmt.Errorf("count quiz answers: %w", err)
	}
	return int(n), nil
}

// QuizzesWithStats returns up to limit quizzes, newest first, older than the
// quiz beforeID (0 = from the newest). state is a Quiz* state, "" = all.
func (d *DB) QuizzesWithStats(ctx context.Context, beforeID int64, state string, limit int) ([]QuizStats, error) {
	if beforeID <= 0 {
		beforeID = math.MaxInt64
	}
	rows, err := d.ReadQ.ListQuizzesWithStats(ctx, sqlc.ListQuizzesWithStatsParams{BeforeID: beforeID, State: state, RowLimit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("list quizzes: %w", err)
	}
	out := make([]QuizStats, len(rows))
	for i, r := range rows {
		out[i] = QuizStats{
			Quiz:        Quiz{ID: r.ID, PokemonID: r.PokemonID, Silhouette: r.Silhouette, Enabled: r.Enabled != 0, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt},
			PokemonName: r.PokemonName, Answered: r.Answered, Correct: r.Correct,
		}
	}
	return out, nil
}

// QuizSilhouettes lists the silhouette of every quiz, enabled or not.
func (d *DB) QuizSilhouettes(ctx context.Context) ([]QuizSilhouette, error) {
	rows, err := d.ReadQ.ListQuizSilhouettes(ctx)
	if err != nil {
		return nil, fmt.Errorf("list quiz silhouettes: %w", err)
	}
	out := make([]QuizSilhouette, len(rows))
	for i, r := range rows {
		out[i] = QuizSilhouette{QuizID: r.ID, PokemonID: r.PokemonID, Silhouette: r.Silhouette, ImageStatus: r.ImageStatus}
	}
	return out, nil
}

// FindPokemonByName returns the catalog row called name; false when unknown.
func (d *DB) FindPokemonByName(ctx context.Context, name string) (PokemonRecord, bool, error) {
	r, err := d.ReadQ.GetPokemonByName(ctx, name)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return PokemonRecord{}, false, nil
	case err != nil:
		return PokemonRecord{}, false, fmt.Errorf("get pokemon by name: %w", err)
	}
	return PokemonRecord{
		ListedPokemon: ListedPokemon{ID: r.ID, Name: r.Name, Types: r.Types, ImageStatus: r.ImageStatus},
		Visible:       r.Position >= 0,
	}, true, nil
}

// QuizCandidates lists every listed Pokémon in catalog order.
func (d *DB) QuizCandidates(ctx context.Context) ([]QuizCandidate, error) {
	rows, err := d.ReadQ.ListQuizCandidates(ctx)
	if err != nil {
		return nil, fmt.Errorf("list quiz candidates: %w", err)
	}
	out := make([]QuizCandidate, len(rows))
	for i, r := range rows {
		out[i] = QuizCandidate{ID: r.ID, Name: r.Name, Types: r.Types, ImageStatus: r.ImageStatus, Taken: r.Taken != 0}
	}
	return out, nil
}

// SetQuizEnabled switches a quiz on or off; false when there is none.
func (d *DB) SetQuizEnabled(ctx context.Context, id int64, enabled bool, nowMillis int64) (bool, error) {
	n, err := d.WriteQ.SetQuizEnabled(ctx, sqlc.SetQuizEnabledParams{Enabled: boolToInt(enabled), UpdatedAt: nowMillis, ID: id})
	if err != nil {
		return false, fmt.Errorf("set quiz enabled: %w", err)
	}
	return n > 0, nil
}

// InsertQuizTx stores a quiz and its options, in the order given, and returns
// the id of the quiz.
func InsertQuizTx(ctx context.Context, tx *sql.Tx, q Quiz, options []QuizOption) (int64, error) {
	s := sqlc.New(tx)
	id, err := s.InsertQuiz(ctx, sqlc.InsertQuizParams{
		PokemonID: q.PokemonID, Silhouette: q.Silhouette, Enabled: boolToInt(q.Enabled), CreatedAt: q.CreatedAt, UpdatedAt: q.CreatedAt,
	})
	if err != nil {
		return 0, fmt.Errorf("insert quiz: %w", err)
	}
	for _, o := range options {
		if err := s.InsertQuizOption(ctx, sqlc.InsertQuizOptionParams{QuizID: id, Name: o.Name, Correct: boolToInt(o.Correct)}); err != nil {
			return 0, fmt.Errorf("insert quiz option: %w", err)
		}
	}
	return id, nil
}

// QuizTx is Quiz inside tx.
func QuizTx(ctx context.Context, tx *sql.Tx, id int64) (Quiz, bool, error) {
	return quiz(ctx, sqlc.New(tx), id)
}

// QuizOptionsTx is QuizOptions inside tx.
func QuizOptionsTx(ctx context.Context, tx *sql.Tx, quizID int64) ([]QuizOption, error) {
	return quizOptions(ctx, sqlc.New(tx), quizID)
}

// QuizAnswerTx returns what userID did with a quiz; false when nothing yet.
func QuizAnswerTx(ctx context.Context, tx *sql.Tx, userID string, quizID int64) (QuizAnswer, bool, error) {
	r, err := sqlc.New(tx).GetQuizAnswer(ctx, sqlc.GetQuizAnswerParams{UserID: userID, QuizID: quizID})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return QuizAnswer{}, false, nil
	case err != nil:
		return QuizAnswer{}, false, fmt.Errorf("get quiz answer: %w", err)
	}
	tried, err := decodeTried(r.Tried)
	if err != nil {
		return QuizAnswer{}, false, err
	}
	return QuizAnswer{Tried: tried, Attempts: int(r.Attempts), Result: r.Result, Credit: r.Credit, Day: r.Day}, true, nil
}

// CountQuizAnswersOnDayTx is QuizAnswersOnDay inside tx.
func CountQuizAnswersOnDayTx(ctx context.Context, tx *sql.Tx, userID, day string) (int, error) {
	n, err := sqlc.New(tx).CountQuizAnswersOnDay(ctx, sqlc.CountQuizAnswersOnDayParams{UserID: userID, Day: day})
	if err != nil {
		return 0, fmt.Errorf("count quiz answers: %w", err)
	}
	return int(n), nil
}

// InsertQuizAnswerTx stores the first answer of (userID, quizID). A second row
// for the pair is refused by the database.
func InsertQuizAnswerTx(ctx context.Context, tx *sql.Tx, userID string, quizID int64, a QuizAnswer, nowMillis int64) error {
	tried, err := encodeTried(a.Tried)
	if err != nil {
		return err
	}
	if err := sqlc.New(tx).InsertQuizAnswer(ctx, sqlc.InsertQuizAnswerParams{
		UserID: userID, QuizID: quizID, Tried: tried, Attempts: int64(a.Attempts), Result: a.Result, Credit: a.Credit,
		Day: a.Day, CreatedAt: nowMillis, UpdatedAt: nowMillis,
	}); err != nil {
		return fmt.Errorf("insert quiz answer: %w", err)
	}
	return nil
}

// UpdateQuizAnswerTx stores a later try.
func UpdateQuizAnswerTx(ctx context.Context, tx *sql.Tx, userID string, quizID int64, a QuizAnswer, nowMillis int64) error {
	tried, err := encodeTried(a.Tried)
	if err != nil {
		return err
	}
	if err := sqlc.New(tx).UpdateQuizAnswer(ctx, sqlc.UpdateQuizAnswerParams{
		Tried: tried, Result: a.Result, Credit: a.Credit, UpdatedAt: nowMillis, UserID: userID, QuizID: quizID,
	}); err != nil {
		return fmt.Errorf("update quiz answer: %w", err)
	}
	return nil
}
