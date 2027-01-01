package pokemon

// JSON của GET /v1/pokemon/{id}, dựng từ bản lưu trong DB.

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

// DetailView is the GET /v1/pokemon/{id} response (api.md §3.2).
type DetailView struct {
	ID               int64                `json:"id"`
	Name             string               `json:"name"`
	ImageURL         string               `json:"imageUrl"`
	ThumbnailURL     string               `json:"thumbnailUrl"`
	HeightDecimeters int                  `json:"heightDecimeters"`
	WeightHectograms int                  `json:"weightHectograms"`
	BaseExperience   int                  `json:"baseExperience"`
	Types            []string             `json:"types"`
	Abilities        []pokeapi.DetailAbil `json:"abilities"`
	Stats            []pokeapi.DetailStat `json:"stats"`
	EvolutionChain   EvolutionView        `json:"evolutionChain"`
	FetchedAt        string               `json:"fetchedAt"`
}

// EvolutionView is one node of the evolution tree with list-style Pokémon info.
type EvolutionView struct {
	Pokemon   Item               `json:"pokemon"`
	Condition *pokeapi.Condition `json:"condition"`
	EvolvesTo []EvolutionView    `json:"evolvesTo"`
}

// view builds the response: stored payload + image URLs from the pokemon
// table + evolution nodes enriched with images and types. Nodes whose id is
// not in the catalog keep their name and get the placeholder and no types.
//
// Payload trong DB không chứa URL ảnh. URL ghép lúc trả lời, nên ảnh vừa tải xong là response đổi theo ngay.
func (s *Service) view(ctx context.Context, rec db.PokemonRecord, stored db.DetailRecord) (DetailView, error) {
	var d pokeapi.Detail
	if err := json.Unmarshal([]byte(stored.Payload), &d); err != nil {
		return DetailView{}, fmt.Errorf("decode stored detail %d: %w", rec.ID, err)
	}
	img, thumb := s.imageURLs(rec.ListedPokemon)
	fetched := time.UnixMilli(stored.FetchedAt)
	if stored.FetchedAt <= 0 {
		fetched = s.clock.Now() // never answer with the zero time
	}
	cache := map[int]db.ListedPokemon{}
	chain, err := s.evolutionView(ctx, d.EvolutionChain, cache)
	if err != nil {
		return DetailView{}, err
	}
	return DetailView{
		ID: rec.ID, Name: rec.Name, ImageURL: img, ThumbnailURL: thumb,
		HeightDecimeters: d.HeightDecimeters, WeightHectograms: d.WeightHectograms, BaseExperience: d.BaseExperience,
		Types: nonNil(d.Types), Abilities: nonNil(d.Abilities), Stats: nonNil(d.Stats),
		EvolutionChain: chain,
		FetchedAt:      text.ISOTime(fetched),
	}, nil
}

func (s *Service) evolutionView(ctx context.Context, n pokeapi.EvolutionNode, cache map[int]db.ListedPokemon) (EvolutionView, error) {
	row, ok := cache[n.Pokemon.ID]
	if !ok {
		rec, found, err := s.store.FindPokemon(ctx, int64(n.Pokemon.ID))
		if err != nil {
			return EvolutionView{}, err
		}
		row = rec.ListedPokemon
		if !found {
			row = db.ListedPokemon{ID: int64(n.Pokemon.ID), Types: "[]", ImageStatus: "pending"}
		}
		cache[n.Pokemon.ID] = row
	}
	img, thumb := s.imageURLs(row)
	v := EvolutionView{
		Pokemon:   Item{ID: row.ID, Name: n.Pokemon.Name, ImageURL: img, ThumbnailURL: thumb, Types: parseTypes(row.Types)},
		Condition: n.Condition,
		EvolvesTo: make([]EvolutionView, 0, len(n.EvolvesTo)),
	}
	for _, c := range n.EvolvesTo {
		cv, err := s.evolutionView(ctx, c, cache)
		if err != nil {
			return EvolutionView{}, err
		}
		v.EvolvesTo = append(v.EvolvesTo, cv)
	}
	return v, nil
}

// Slice nil được encode thành `null`; app mong nhận mảng, nên đổi thành [] để không vỡ kiểu List<T> non-null.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
