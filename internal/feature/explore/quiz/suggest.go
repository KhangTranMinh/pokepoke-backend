package quiz

// Giúp người vận hành ở /admin/operations/quizzes chọn Pokémon: tìm trong danh mục, gợi ý 3 tên sai.

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/images"
)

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
