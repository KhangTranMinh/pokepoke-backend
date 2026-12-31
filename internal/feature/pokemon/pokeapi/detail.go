package pokeapi

// Model của MÌNH (sau khi map), lưu dạng JSON trong bảng pokemon_detail. Model của PokeAPI nằm ở dto.go.

import "time"

// Detail is the Pokémon detail payload of docs/api.md §3.2 as stored in
// pokemon_detail.payload. It has no image URLs, and evolution nodes carry only
// id and name: the service adds imageUrl / thumbnailUrl / types per request
// from its own tables (design.md §4, §5.3).
type Detail struct {
	ID               int           `json:"id"`
	Name             string        `json:"name"`
	HeightDecimeters int           `json:"heightDecimeters"`
	WeightHectograms int           `json:"weightHectograms"`
	BaseExperience   int           `json:"baseExperience"` // 0 when PokeAPI has none
	Types            []string      `json:"types"`
	Abilities        []DetailAbil  `json:"abilities"`
	Stats            []DetailStat  `json:"stats"`
	EvolutionChain   EvolutionNode `json:"evolutionChain"`
	FetchedAt        time.Time     `json:"fetchedAt"` // set by the service (Clock); the mapper leaves it zero
}

// DetailAbil is an ability entry.
type DetailAbil struct {
	Name     string `json:"name"`
	IsHidden bool   `json:"isHidden"`
}

// DetailStat is a base stat entry.
type DetailStat struct {
	Name      string `json:"name"`
	BaseValue int    `json:"baseValue"`
}

// EvolutionNode is one node of the evolution tree.
type EvolutionNode struct {
	Pokemon   EvolutionPokemon `json:"pokemon"`
	Condition *Condition       `json:"condition"` // nil (null) at the root and when PokeAPI lists no details
	EvolvesTo []EvolutionNode  `json:"evolvesTo"`
}

// EvolutionPokemon identifies the Pokémon of a node (species id and name).
type EvolutionPokemon struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Condition is evolution_details[0] reduced to what api.md §3.2 exposes.
type Condition struct {
	Trigger  string  `json:"trigger"`
	MinLevel *int    `json:"minLevel"`
	Item     *string `json:"item"`
}
