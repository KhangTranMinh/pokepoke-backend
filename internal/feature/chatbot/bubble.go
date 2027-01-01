package chatbot

// Các mảnh của một câu trả lời, mang đủ dữ liệu để app không phải gọi thêm API.

import (
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
)

// Bubble is one piece of an answer. Only the fields of its Type are set.
type Bubble struct {
	Type         string `json:"type"`
	Text         string `json:"text,omitempty"`
	FallbackText string `json:"fallbackText,omitempty"` // every type but text

	PokemonID int64                  `json:"pokemonId,omitempty"` // image
	ImageURL  string                 `json:"imageUrl,omitempty"`  // image
	Pokemon   *pokemon.Item          `json:"pokemon,omitempty"`   // pokemon_card, stats
	Items     []pokemon.Item         `json:"items,omitempty"`     // pokemon_list
	Stats     []pokeapi.DetailStat   `json:"stats,omitempty"`     // stats
	Total     int                    `json:"total,omitempty"`     // stats
	Chain     *pokemon.EvolutionView `json:"chain,omitempty"`     // evolution_chain
	Left      *CompareSide           `json:"left,omitempty"`      // compare
	Right     *CompareSide           `json:"right,omitempty"`     // compare
}

// CompareSide is one half of a compare bubble.
type CompareSide struct {
	Pokemon          pokemon.Item         `json:"pokemon"`
	Stats            []pokeapi.DetailStat `json:"stats"`
	Total            int                  `json:"total"`
	HeightDecimeters int                  `json:"heightDecimeters"`
	WeightHectograms int                  `json:"weightHectograms"`
}

func card(p *entry) Bubble {
	item := p.item
	text := p.display
	if len(item.Types) > 0 {
		text += " (" + strings.Join(item.Types, ", ") + ")"
	}
	return Bubble{Type: BubbleCard, FallbackText: text, Pokemon: &item}
}
