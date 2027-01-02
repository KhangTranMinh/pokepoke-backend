package quiz

// GET /v1/quizzes/random: lấy quiz để chơi. Không gì trả về ở đây nói được đáp án.

import (
	"context"
	"fmt"
)

// Reasons GET /v1/quizzes/random has nothing (api.md §16.1).
const (
	EmptyDailyLimit = "daily_limit"
	EmptyNoQuiz     = "no_quiz"
)

// MaxList is the most quizzes one request returns.
const MaxList = 10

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

// List is the response of GET /v1/quizzes/random.
type List struct {
	Items       []Item  `json:"items"`
	Daily       Daily   `json:"daily"`
	EmptyReason *string `json:"emptyReason"`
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
