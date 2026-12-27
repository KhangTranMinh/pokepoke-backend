package quiz

// Giúp người vận hành ở /admin/quizzes chọn Pokémon: gợi ý 3 tên sai và tạo nhiều quiz một lần.
// Quiz tạo hàng loạt luôn ở trạng thái tắt, chờ duyệt.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/images"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// MaxBulk is the most quizzes one bulk creation draws.
const MaxBulk = 50

// firstFormID is where PokeAPI numbers alternative forms (mega, costumes, ...).
// Their silhouettes are often those of the normal form, so they are not picked
// at random nor suggested; the operator can still name one.
const firstFormID = 10000

// Candidate is a listed Pokémon as the operator picks it.
type Candidate struct {
	ID      int64
	Name    string
	Types   []string
	Artwork bool // the artwork is downloaded
	Taken   bool // has a quiz that is on or waiting for review
}

// Catalog is every listed Pokémon, in Pokédex order.
type Catalog []Candidate

// Catalog reads the Pokémon a quiz can be about.
func (s *Service) Catalog(ctx context.Context) (Catalog, error) {
	rows, err := s.store.QuizCandidates(ctx)
	if err != nil {
		return nil, err
	}
	out := make(Catalog, len(rows))
	for i, r := range rows {
		c := Candidate{ID: r.ID, Name: r.Name, Artwork: r.ImageStatus == images.StatusCached, Taken: r.Taken}
		if err := json.Unmarshal([]byte(r.Types), &c.Types); err != nil {
			return nil, fmt.Errorf("types of pokemon %d: %w", r.ID, err)
		}
		out[i] = c
	}
	return out, nil
}

// Find looks up a Pokémon by its name or number, as typed.
func (c Catalog) Find(input string) (Candidate, bool) {
	input = strings.ToLower(strings.TrimSpace(input))
	id, err := strconv.ParseInt(input, 10, 64)
	for _, p := range c {
		if p.Name == input || (err == nil && p.ID == id) {
			return p, true
		}
	}
	return Candidate{}, false
}

// Eligible are the Pokémon a random bulk creation picks from: artwork
// downloaded, no quiz that is on or waiting, not an alternative form.
func (c Catalog) Eligible() Catalog {
	var out Catalog
	for _, p := range c {
		if p.Artwork && !p.Taken && p.ID < firstFormID {
			out = append(out, p)
		}
	}
	return out
}

// species is the part of a name shared by the forms of a Pokémon.
func species(name string) string {
	s, _, _ := strings.Cut(name, "-")
	return s
}

// Suggest picks wrong names for a quiz about answer: one whose name looks like
// it, then others sharing a type, then anything. No two names are of the same
// species. Fewer than WrongNames come back only from a tiny catalog.
func (c Catalog) Suggest(answer Candidate) ([]string, error) {
	type near struct {
		name     string
		distance int
	}
	var similar []near
	var sameType, rest []string
	for _, p := range c {
		if p.ID >= firstFormID || species(p.Name) == species(answer.Name) {
			continue
		}
		if d := distance(p.Name, answer.Name); d <= max(2, len(answer.Name)/3) || commonPrefix(p.Name, answer.Name) >= 4 {
			similar = append(similar, near{p.Name, d})
		}
		if slices.ContainsFunc(p.Types, func(t string) bool { return slices.Contains(answer.Types, t) }) {
			sameType = append(sameType, p.Name)
		}
		rest = append(rest, p.Name)
	}
	slices.SortStableFunc(similar, func(a, b near) int { return cmp.Compare(a.distance, b.distance) })
	nearest := make([]string, 0, 5)
	for _, n := range similar[:min(len(similar), cap(nearest))] {
		nearest = append(nearest, n.name)
	}
	for _, list := range [][]string{nearest, sameType, rest} {
		if err := shuffle(list); err != nil {
			return nil, err
		}
	}
	out := make([]string, 0, WrongNames)
	used := map[string]bool{}
	take := func(names []string, limit int) {
		for _, n := range names {
			if len(out) < limit && !used[species(n)] {
				used[species(n)] = true
				out = append(out, n)
			}
		}
	}
	take(nearest, 1)
	take(sameType, WrongNames)
	take(nearest, WrongNames)
	take(rest, WrongNames)
	return out, nil
}

// distance is the edit distance between two names.
func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

func commonPrefix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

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

// Ready reports whether quizzes can be created (the image cache is on).
func (s *Service) Ready() bool { return s.files != nil }

// ThumbURL is where the thumbnail of a Pokémon's artwork is served.
func (s *Service) ThumbURL(pokemonID int64) string {
	return s.cfg.ImageBaseURL + "/thumb/" + strconv.FormatInt(pokemonID, 10) + ".png"
}

// Stats returns one quiz with its answers counted; ErrNotFound.
func (s *Service) Stats(ctx context.Context, id int64) (db.QuizStats, error) {
	rows, err := s.store.QuizzesWithStats(ctx, id+1, "", 1)
	if err != nil {
		return db.QuizStats{}, err
	}
	if len(rows) == 0 || rows[0].ID != id {
		return db.QuizStats{}, ErrNotFound
	}
	return rows[0], nil
}
