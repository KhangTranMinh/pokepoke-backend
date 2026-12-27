package quiz

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

func TestSuggest_PrefersASimilarNameAndTheSameTypeAndNeverTheSameSpecies(t *testing.T) {
	catalog := Catalog{
		{ID: 25, Name: "pikachu", Types: []string{"electric"}},
		{ID: 172, Name: "pichu", Types: []string{"fairy"}},
		{ID: 26, Name: "raichu", Types: []string{"electric"}},
		{ID: 100, Name: "voltorb", Types: []string{"electric"}},
		{ID: 1, Name: "bulbasaur", Types: []string{"grass"}},
		{ID: 4, Name: "charmander", Types: []string{"fire"}},
		{ID: 7, Name: "squirtle", Types: []string{"water"}},
		{ID: 10199, Name: "pikachu-gmax", Types: []string{"electric"}},
		{ID: 10001, Name: "deoxys-attack", Types: []string{"electric"}},
	}
	for range 30 {
		got, err := catalog.Suggest(catalog[0])
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(got)
		if len(got) != 3 || len(slices.Compact(slices.Clone(got))) != 3 {
			t.Fatalf("suggestions: %v", got)
		}
		if !slices.Contains(got, "raichu") && !slices.Contains(got, "pichu") {
			t.Fatalf("no similar name: %v", got)
		}
		if !slices.Contains(got, "voltorb") && !slices.Contains(got, "raichu") {
			t.Fatalf("no name of the same type: %v", got)
		}
		for _, n := range got {
			if n == "pikachu" || n == "pikachu-gmax" || n == "deoxys-attack" {
				t.Fatalf("suggested %q", n)
			}
		}
	}
}

func TestCreateBulk_StopsWhenTheTimeIsUpAndReportsTheRest(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e.svc.store = cancelAfterList{e.svc.store, cancel}
	res, err := e.svc.CreateBulk(ctx, nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Created) != 0 || len(res.Skipped) != 3 || res.Skipped[0].Reason != SkipOutOfTime {
		t.Fatalf("result: %+v", res)
	}
}

func TestCreateBulk_NeedsImagesAndCapsAtTheMaximum(t *testing.T) {
	e := newEnv(t)
	res, err := e.svc.CreateBulk(t.Context(), nil, 100)
	if err != nil || len(res.Created) != len(pokemonNames) {
		t.Fatalf("%+v %v", res, err)
	}
	if res, err = e.svc.CreateBulk(t.Context(), nil, 5); err != nil || len(res.Created) != 0 {
		t.Fatalf("all taken: %+v %v", res, err)
	}
	e.svc.files = nil
	if _, err := e.svc.CreateBulk(t.Context(), nil, 1); !errors.Is(err, ErrNoImages) || e.svc.Ready() {
		t.Fatalf("no images: %v", err)
	}
}

// cancelAfterList ends the context once the catalog is read.
type cancelAfterList struct {
	Store
	cancel context.CancelFunc
}

func (s cancelAfterList) QuizCandidates(ctx context.Context) ([]db.QuizCandidate, error) {
	defer s.cancel()
	return s.Store.QuizCandidates(ctx)
}
