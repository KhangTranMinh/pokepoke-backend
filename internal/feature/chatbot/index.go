package chatbot

// Chỉ mục trong RAM của mọi Pokémon: tên (để nhận ra trong câu hỏi) và số liệu từ pokemon_detail (để trả lời).
// Dựng xong thì không sửa nữa; dữ liệu đổi thì dựng bản mới rồi tráo con trỏ (xem engine.go).

import (
	"encoding/json"
	"log/slog"
	"slices"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const (
	imageCached = "cached"
	// Alternate forms (mega, regional, ...) have ids from 10000. They are found
	// by name but left out of lists, rankings and random picks.
	firstFormID = 10000
)

// entry is one Pokémon of the index. detail is nil when not cached yet.
type entry struct {
	id      int64
	name    string // PokeAPI key
	display string
	item    pokemon.Item
	cached  bool // artwork downloaded
	detail  *pokeapi.Detail
}

// stat returns a base stat, or the value a superlative ranks by.
func (e *entry) stat(key string) (int, bool) {
	if e.detail == nil {
		return 0, false
	}
	switch key {
	case "height":
		return e.detail.HeightDecimeters, e.detail.HeightDecimeters > 0
	case "weight":
		return e.detail.WeightHectograms, e.detail.WeightHectograms > 0
	case "total":
		total := 0
		for _, s := range e.detail.Stats {
			total += s.BaseValue
		}
		return total, total > 0
	}
	for _, s := range e.detail.Stats {
		if s.Name == key {
			return s.BaseValue, true
		}
	}
	return 0, false
}

type fuzzyName struct {
	name string
	id   int64
}

// index is immutable once built.
type index struct {
	list     []*entry // catalog order
	byID     map[int64]*entry
	names    map[string]int64 // normalised name or alias -> id
	maxWords int              // longest name, in words
	// fuzzy holds the names long enough to be guessed from a typo, by first letter.
	fuzzy map[byte][]fuzzyName

	special     map[string]string // display names that are not title-cased keys
	placeholder string            // image of a Pokémon outside the catalog
}

func buildIndex(rows []db.ChatbotPokemon, f *ruleFile, imageBaseURL string, log *slog.Logger) *index {
	placeholder, _ := pokemon.ImageURLs(imageBaseURL, 0, "")
	x := &index{
		byID: map[int64]*entry{}, names: map[string]int64{}, fuzzy: map[byte][]fuzzyName{},
		special: f.DisplayNames, placeholder: placeholder,
	}
	for _, r := range rows {
		image, thumb := pokemon.ImageURLs(imageBaseURL, r.ID, r.ImageStatus)
		types := []string{}
		if err := json.Unmarshal([]byte(r.Types), &types); err != nil || types == nil {
			types = []string{}
		}
		e := &entry{
			id: r.ID, name: r.Name, display: displayName(r.Name, f.DisplayNames), cached: r.ImageStatus == imageCached,
			item: pokemon.Item{ID: r.ID, Name: r.Name, ImageURL: image, ThumbnailURL: thumb, Types: types},
		}
		if r.Payload != "" {
			var d pokeapi.Detail
			if err := json.Unmarshal([]byte(r.Payload), &d); err != nil {
				log.Warn("chatbot index: unreadable detail", "pokemonId", r.ID, "error", err)
			} else {
				e.detail = &d
				if len(e.item.Types) == 0 && d.Types != nil {
					e.item.Types = d.Types
				}
			}
		}
		x.list = append(x.list, e)
		x.byID[e.id] = e
	}
	// Real names first, so an alias never takes a name away.
	for _, e := range x.list {
		x.addName(e.name, e.id)
	}
	// "giratina-altered" is called "Giratina": the species name of the default
	// form is in its evolution chain.
	for _, e := range x.list {
		if e.detail == nil || e.id >= firstFormID {
			continue
		}
		if species, ok := findNode(e.detail.EvolutionChain, int(e.id)); ok && species.Pokemon.Name != e.name &&
			strings.HasPrefix(e.name, species.Pokemon.Name+"-") {
			e.display = displayName(species.Pokemon.Name, f.DisplayNames)
			x.addName(species.Pokemon.Name, e.id)
		}
	}
	for alias, name := range f.NameAliases {
		if id, ok := x.names[plain(name)]; ok {
			x.addName(alias, id)
		}
	}
	for first, list := range x.fuzzy {
		slices.SortFunc(list, func(a, b fuzzyName) int {
			if a.id != b.id {
				return int(a.id - b.id)
			}
			return strings.Compare(a.name, b.name)
		})
		x.fuzzy[first] = list
	}
	return x
}

// addName registers name ("mr-mime" as "mr mime" and "mrmime").
func (x *index) addName(name string, id int64) {
	spaced := plain(name)
	if spaced == "" {
		return
	}
	joined := strings.ReplaceAll(spaced, " ", "")
	for _, n := range []string{spaced, joined} {
		if _, ok := x.names[n]; ok {
			continue
		}
		x.names[n] = id
		x.maxWords = max(x.maxWords, strings.Count(n, " ")+1)
		if !strings.Contains(n, " ") {
			x.fuzzy[n[0]] = append(x.fuzzy[n[0]], fuzzyName{n, id})
		}
	}
}

// displayName is the name written in replies and suggestions; tokenize gives
// back the words of the PokeAPI key.
func displayName(name string, special map[string]string) string {
	if s, ok := special[name]; ok {
		return s
	}
	words := strings.Split(name, "-")
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

// findNode returns the node of species id in an evolution tree.
func findNode(n pokeapi.EvolutionNode, id int) (pokeapi.EvolutionNode, bool) {
	if n.Pokemon.ID == id {
		return n, true
	}
	for _, c := range n.EvolvesTo {
		if found, ok := findNode(c, id); ok {
			return found, true
		}
	}
	return pokeapi.EvolutionNode{}, false
}

// parentNode returns the node that evolves into species id.
func parentNode(n pokeapi.EvolutionNode, id int) (pokeapi.EvolutionNode, bool) {
	for _, c := range n.EvolvesTo {
		if c.Pokemon.ID == id {
			return n, true
		}
		if found, ok := parentNode(c, id); ok {
			return found, true
		}
	}
	return pokeapi.EvolutionNode{}, false
}
