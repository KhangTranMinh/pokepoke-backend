package quiz

import (
	"context"
	"errors"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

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
