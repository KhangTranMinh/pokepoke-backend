package fakes

import (
	"context"
	"sync"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards/tcgdex"
)

// Cards is TCGdex for the dashboard tests: one card, Charizard.
type Cards struct {
	mu   sync.Mutex
	art  []byte
	err  error
	page int
}

// NewCards returns the fake with art as the picture of the card.
func NewCards(art []byte) *Cards { return &Cards{art: art} }

// Search answers one card, none for "nothing".
func (f *Cards) Search(_ context.Context, name string, page, _ int) ([]tcgdex.CardSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.page = page
	if name == "nothing" {
		return nil, f.err
	}
	return []tcgdex.CardSummary{{ID: "base1-4", Name: "Charizard <b>", Image: "https://assets.tcgdex.net/en/base/base1/4"}}, f.err
}

// Card answers base1-4 only.
func (f *Cards) Card(_ context.Context, id string) (tcgdex.Card, error) {
	if id != "base1-4" {
		return tcgdex.Card{}, tcgdex.ErrNotFound
	}
	c := tcgdex.Card{CardSummary: tcgdex.CardSummary{ID: id, Name: "Charizard", Image: "https://assets.tcgdex.net/en/base/base1/4"}, Rarity: "Rare"}
	c.Set.Name = "Base Set"
	f.mu.Lock()
	defer f.mu.Unlock()
	return c, f.err
}

// Image returns the picture.
func (f *Cards) Image(context.Context, string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.art, f.err
}

// Fail makes every call answer err.
func (f *Cards) Fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// Page is the page of the last search.
func (f *Cards) Page() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.page
}
