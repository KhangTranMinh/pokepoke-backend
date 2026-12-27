package server

import (
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// FlagSettings is the stored settings of the flag "quiz".
func (e *Env) FlagSettings() flags.Settings {
	s, _ := e.Cfg.Flags.Settings("quiz")
	return s
}

// QuizList is the stored quizzes.
func (e *Env) QuizList(t *testing.T) []db.QuizStats {
	t.Helper()
	list, err := e.DB.QuizzesWithStats(t.Context(), 0, "", 200)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// RewardList is the stored rewards.
func (e *Env) RewardList(t *testing.T) []db.RewardStats {
	t.Helper()
	list, err := e.DB.Rewards(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// CardBalance is the stored balance of a virtual card.
func (e *Env) CardBalance(t *testing.T, id int64) int64 {
	t.Helper()
	c, ok, err := e.DB.VirtualCard(t.Context(), id)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	return c.Balance
}
