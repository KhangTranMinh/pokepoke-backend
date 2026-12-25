package db

import (
	"database/sql"
	"slices"
	"testing"
)

func TestQuiz_StoreRoundTripAndConstraints(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	if err := d.CreateUser(ctx, NewUser{ID: "u1", Email: "a@example.com", DisplayName: "A", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := d.ApplyCatalog(ctx, []CatalogItem{{ID: 1, Name: "bulbasaur"}}, 1); err != nil {
		t.Fatal(err)
	}
	if p, ok, err := d.FindPokemonByName(ctx, "bulbasaur"); err != nil || !ok || p.ID != 1 || !p.Visible {
		t.Fatal(p, ok, err)
	}
	if _, ok, err := d.FindPokemonByName(ctx, "nobody"); err != nil || ok {
		t.Fatal(ok, err)
	}
	options := []QuizOption{{Name: "a"}, {Name: "bulbasaur", Correct: true}}
	var id int64
	insert := func(q Quiz, o []QuizOption) error {
		return d.InTx(ctx, func(tx *sql.Tx) (err error) {
			id, err = InsertQuizTx(ctx, tx, q, o)
			return err
		})
	}
	if err := insert(Quiz{PokemonID: 1, Silhouette: "x.png", Enabled: true, CreatedAt: 5}, options); err != nil {
		t.Fatal(err)
	}
	quizID := id
	for name, err := range map[string]error{
		"silhouette used twice": insert(Quiz{PokemonID: 1, Silhouette: "x.png"}, options),
		"two right answers":     insert(Quiz{PokemonID: 1, Silhouette: "y.png"}, []QuizOption{{Name: "a", Correct: true}, {Name: "b", Correct: true}}),
		"unknown pokemon":       insert(Quiz{PokemonID: 9, Silhouette: "z.png"}, options),
	} {
		if err == nil {
			t.Error(name, ": stored")
		}
	}
	got, err := d.QuizOptions(ctx, quizID)
	if err != nil || len(got) != 2 || got[0].Name != "a" || got[0].Correct || !got[1].Correct {
		t.Fatal(got, err)
	}
	if fresh, err := d.NewQuizzes(ctx, "u1", 10); err != nil || len(fresh) != 1 || fresh[0].Silhouette != "x.png" {
		t.Fatal(fresh, err)
	}
	answer := QuizAnswer{Tried: []int64{got[0].ID}, Attempts: 2, Result: "wrong_retry", Day: "2026-12-28"}
	insertAnswer := func() error {
		return d.InTx(ctx, func(tx *sql.Tx) error { return InsertQuizAnswerTx(ctx, tx, "u1", quizID, answer, 7) })
	}
	if err := insertAnswer(); err != nil {
		t.Fatal(err)
	}
	if insertAnswer() == nil {
		t.Fatal("two answers of one user for one quiz")
	}
	open, err := d.OpenQuizzes(ctx, "u1", 10)
	if err != nil || len(open) != 1 || open[0].Attempts != 2 || !slices.Equal(open[0].Tried, answer.Tried) {
		t.Fatal(open, err)
	}
	if n, err := d.QuizAnswersOnDay(ctx, "u1", "2026-12-28"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	answer.Tried, answer.Result, answer.Credit = append(answer.Tried, got[1].ID), "correct", 5
	err = d.InTx(ctx, func(tx *sql.Tx) error {
		if err := UpdateQuizAnswerTx(ctx, tx, "u1", quizID, answer, 8); err != nil {
			return err
		}
		a, ok, err := QuizAnswerTx(ctx, tx, "u1", quizID)
		if err != nil || !ok || a.Result != "correct" || a.Credit != 5 || len(a.Tried) != 2 {
			t.Error(a, ok, err)
		}
		n, err := CountQuizAnswersOnDayTx(ctx, tx, "u1", "2026-12-28")
		if err != nil || n != 1 {
			t.Error(n, err)
		}
		q, ok, err := QuizTx(ctx, tx, quizID)
		if err != nil || !ok || q.PokemonID != 1 {
			t.Error(q, ok, err)
		}
		o, err := QuizOptionsTx(ctx, tx, quizID)
		if err != nil || len(o) != 2 {
			t.Error(o, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if list, err := d.QuizSilhouettes(ctx); err != nil || len(list) != 1 || list[0].ImageStatus != "pending" {
		t.Fatal(list, err)
	}
	if stats, err := d.QuizzesWithStats(ctx, 0, "", 10); err != nil || len(stats) != 1 || stats[0].Answered != 1 || stats[0].Correct != 1 {
		t.Fatal(stats, err)
	}
	if ok, err := d.SetQuizEnabled(ctx, quizID, false, 9); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if q, ok, err := d.Quiz(ctx, quizID); err != nil || !ok || q.Enabled {
		t.Fatal(q, ok, err)
	}
	// Deleting the account takes its answers along.
	if _, err := d.Write.ExecContext(ctx, "DELETE FROM users WHERE id = 'u1'"); err != nil {
		t.Fatal(err)
	}
	if stats, err := d.QuizzesWithStats(ctx, 0, "", 10); err != nil || stats[0].Answered != 0 {
		t.Fatal(stats, err)
	}
	// A broken database is an error, not "nothing".
	_ = d.Close()
	_, _, err1 := d.Quiz(ctx, quizID)
	_, err2 := d.QuizOptions(ctx, quizID)
	_, err3 := d.OpenQuizzes(ctx, "u1", 1)
	_, err4 := d.NewQuizzes(ctx, "u1", 1)
	_, err5 := d.QuizAnswersOnDay(ctx, "u1", "")
	_, err6 := d.QuizzesWithStats(ctx, 0, "", 1)
	_, err7 := d.QuizSilhouettes(ctx)
	_, _, err8 := d.FindPokemonByName(ctx, "a")
	_, err9 := d.SetQuizEnabled(ctx, quizID, true, 1)
	for i, err := range []error{err1, err2, err3, err4, err5, err6, err7, err8, err9} {
		if err == nil {
			t.Error("no error from call", i+1)
		}
	}
}
