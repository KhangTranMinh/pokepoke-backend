package pokeapi

// DTO của PokeAPI, chỉ khai báo các trường cần dùng (như data class cho Retrofit).

// DTOs hold only the PokeAPI fields the backend uses; encoding/json ignores
// the rest. Shapes follow https://pokeapi.co/api/v2/ (samples in testdata/).

// NamedRef is PokeAPI's {name, url} reference.
type NamedRef struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// ListItem is one entry of GET /pokemon, with the id parsed from the URL.
type ListItem struct {
	ID   int
	Name string
}

type pokemonList struct {
	Results []NamedRef `json:"results"`
}

// Pokemon is GET /pokemon/{id}.
type Pokemon struct {
	ID             int           `json:"id"`
	Name           string        `json:"name"`
	Height         int           `json:"height"`
	Weight         int           `json:"weight"`
	BaseExperience *int          `json:"base_experience"` // null for some forms
	Types          []PokemonType `json:"types"`
	Abilities      []Ability     `json:"abilities"`
	Stats          []Stat        `json:"stats"`
	Species        NamedRef      `json:"species"`
}

// PokemonType is one entry of Pokemon.Types.
type PokemonType struct {
	Slot int      `json:"slot"`
	Type NamedRef `json:"type"`
}

// Ability is one entry of Pokemon.Abilities.
type Ability struct {
	IsHidden bool     `json:"is_hidden"`
	Slot     int      `json:"slot"`
	Ability  NamedRef `json:"ability"`
}

// Stat is one entry of Pokemon.Stats.
type Stat struct {
	BaseStat int      `json:"base_stat"`
	Stat     NamedRef `json:"stat"`
}

// Species is GET /pokemon-species/{id}.
type Species struct {
	ID             int      `json:"id"`
	Name           string   `json:"name"`
	EvolutionChain NamedRef `json:"evolution_chain"`
}

// EvolutionChain is GET /evolution-chain/{id}.
type EvolutionChain struct {
	ID    int       `json:"id"`
	Chain ChainLink `json:"chain"`
}

// ChainLink is one node of the evolution tree.
type ChainLink struct {
	Species          NamedRef          `json:"species"`
	EvolutionDetails []EvolutionDetail `json:"evolution_details"`
	EvolvesTo        []ChainLink       `json:"evolves_to"`
}

// EvolutionDetail is one way of reaching a ChainLink; the root has none.
type EvolutionDetail struct {
	Trigger  *NamedRef `json:"trigger"`
	MinLevel *int      `json:"min_level"`
	Item     *NamedRef `json:"item"`
}
