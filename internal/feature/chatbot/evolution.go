package chatbot

import (
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
)

// evolutionView is the shape of evolutionChain of api.md §3.2.
func (x *index) evolutionView(n pokeapi.EvolutionNode) pokemon.EvolutionView {
	item := pokemon.Item{ID: int64(n.Pokemon.ID), Types: []string{}}
	if p := x.byID[item.ID]; p != nil {
		item = p.item
	} else {
		// Not in the catalog: the placeholder, as the detail endpoint does.
		item.ImageURL, item.ThumbnailURL = x.placeholder, x.placeholder
	}
	item.Name = n.Pokemon.Name
	v := pokemon.EvolutionView{Pokemon: item, Condition: n.Condition, EvolvesTo: make([]pokemon.EvolutionView, 0, len(n.EvolvesTo))}
	for _, c := range n.EvolvesTo {
		v.EvolvesTo = append(v.EvolvesTo, x.evolutionView(c))
	}
	return v
}

// chainText is "Pichu → Pikachu → Raichu", branches separated by " / ".
func (x *index) chainText(n pokeapi.EvolutionNode) string {
	name := displayName(n.Pokemon.Name, x.special)
	if len(n.EvolvesTo) == 0 {
		return name
	}
	next := make([]string, len(n.EvolvesTo))
	for i, c := range n.EvolvesTo {
		next[i] = x.chainText(c)
	}
	return name + " → " + strings.Join(next, " / ")
}
