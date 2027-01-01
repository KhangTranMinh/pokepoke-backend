package quiz

// Tạo nhiều quiz một lần từ /admin/operations/quizzes. Quiz tạo hàng loạt luôn ở trạng thái tắt, chờ duyệt.

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// MaxBulk is the most quizzes one bulk creation draws.
const MaxBulk = 50

// BulkQuiz is a quiz a bulk creation made.
type BulkQuiz struct {
	ID   int64
	Name string
}

// BulkSkip is a Pokémon a bulk creation left out, and why.
type BulkSkip struct{ Name, Reason string }

// BulkResult is what a bulk creation did.
type BulkResult struct {
	Created []BulkQuiz
	Skipped []BulkSkip
}

// Reasons of a BulkSkip.
const (
	SkipTaken      = "already has a quiz that is on or waiting for review"
	SkipNoArtwork  = "artwork not downloaded"
	SkipOpaque     = "artwork has no transparent background"
	SkipFailed     = "failed (see the log page)"
	SkipOutOfTime  = "not tried: out of time, create again"
	SkipFewChoices = "not enough other Pokémon for wrong names"
)

// CreateBulk makes switched-off quizzes about the Pokémon ids, or about count
// random eligible ones when ids is empty, MaxBulk at most. They are created in
// a random order, so ascending quiz ids do not follow the Pokédex. A Pokémon
// that cannot be drawn is reported and the others go on; ctx ending stops the
// work, keeping what is done.
func (s *Service) CreateBulk(ctx context.Context, ids []int64, count int) (BulkResult, error) {
	var res BulkResult
	if s.files == nil {
		return res, ErrNoImages
	}
	s.bulk.Lock()
	defer s.bulk.Unlock()
	catalog, err := s.Catalog(ctx)
	if err != nil {
		return res, fmt.Errorf("create quizzes: %w", err)
	}
	var picked Catalog
	if len(ids) == 0 {
		picked = catalog.Eligible()
	} else {
		for _, p := range catalog {
			if slices.Contains(ids, p.ID) {
				picked = append(picked, p)
			}
		}
		count = len(picked)
	}
	if err := shuffle(picked); err != nil {
		return res, fmt.Errorf("create quizzes: %w", err)
	}
	for _, p := range picked[:max(0, min(len(picked), count, MaxBulk))] {
		skip := func(reason string) { res.Skipped = append(res.Skipped, BulkSkip{Name: p.Name, Reason: reason}) }
		if ctx.Err() != nil {
			skip(SkipOutOfTime)
			continue
		}
		if p.Taken {
			skip(SkipTaken)
			continue
		}
		wrong, err := catalog.Suggest(p)
		if err != nil {
			return res, fmt.Errorf("create quizzes: %w", err)
		}
		id, err := s.Create(ctx, p.ID, wrong, false)
		switch {
		case err == nil:
			res.Created = append(res.Created, BulkQuiz{ID: id, Name: p.Name})
		case ctx.Err() != nil:
			skip(SkipOutOfTime)
		case errors.Is(err, ErrNoArtwork):
			skip(SkipNoArtwork)
		case errors.Is(err, ErrNoTransparency):
			skip(SkipOpaque)
		case errors.Is(err, ErrInvalidNames):
			skip(SkipFewChoices)
		default:
			s.log.WarnContext(ctx, "quiz not created", "pokemonId", p.ID, "error", err)
			skip(SkipFailed)
		}
	}
	return res, nil
}
