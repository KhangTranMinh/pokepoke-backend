package pokemon

// Chi tiết Pokémon theo kiểu cache "stale-while-revalidate":
//   có bản lưu < 30 ngày   -> trả luôn
//   có bản lưu cũ hơn      -> vẫn trả luôn bản cũ, làm mới ở nền cho lần sau
//   chưa có                -> gọi PokeAPI, lưu, rồi trả (chỉ người đầu tiên phải chờ)
// Tương tự offline-first với Room trong app, chỉ khác là cache dùng chung cho mọi người dùng.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

// Detail cache timing (design.md §5.2).
const (
	// DetailTTL is how long a stored detail is served without a refresh.
	DetailTTL = 30 * 24 * time.Hour
	// fetchTimeout bounds one pokemon -> species -> chain fetch (the client
	// already retries each request; this caps the whole sequence).
	fetchTimeout = 60 * time.Second
	// refreshRetryAfter is the pause before a failed background refresh of the
	// same id is tried again, so a PokeAPI outage is not hammered by every
	// request for a stale detail.
	refreshRetryAfter = 5 * time.Minute
	// maxBackgroundRefreshes bounds concurrent background refreshes; a request
	// that finds the limit reached just serves the stored copy.
	maxBackgroundRefreshes = 4
)

// Errors of the detail use case; the handler maps them to api.md §7 codes.
var (
	// ErrPokemonNotFound: the id is not (or no longer) in the catalog, or PokeAPI says 404.
	ErrPokemonNotFound = errors.New("pokemon: not found")
	// ErrUpstream: PokeAPI failed and there is no stored copy to serve.
	ErrUpstream = errors.New("pokemon: upstream unavailable")
	errClosed   = errors.New("pokemon: service closed")
)

// DetailResult is the GET /v1/pokemon/{id} response (api.md §3.2).
type DetailResult struct {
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
	EvolutionChain   Evolution            `json:"evolutionChain"`
	FetchedAt        string               `json:"fetchedAt"`
}

// Evolution is one node of the evolution tree with list-style Pokémon info.
type Evolution struct {
	Pokemon   Item               `json:"pokemon"`
	Condition *pokeapi.Condition `json:"condition"`
	EvolvesTo []Evolution        `json:"evolvesTo"`
}

// Detail returns the detail of one Pokémon (design.md §5.2): a stored copy
// younger than DetailTTL as is, an older one immediately plus a background
// refresh, none by fetching from PokeAPI (deduplicated per id). PokeAPI
// failing with a stored copy serves the copy; without one it is ErrUpstream.
// Ids outside the visible catalog are ErrPokemonNotFound without calling
// PokeAPI; ErrNotReady if the catalog was never synced.
func (s *Service) Detail(ctx context.Context, id int64) (DetailResult, error) {
	rec, ok, err := s.store.FindPokemon(ctx, id)
	if err != nil {
		return DetailResult{}, err
	}
	if !ok || !rec.Visible {
		if !ok {
			if _, synced, err := s.store.CatalogSyncedAt(ctx); err != nil {
				return DetailResult{}, err
			} else if !synced {
				return DetailResult{}, ErrNotReady
			}
		}
		return DetailResult{}, ErrPokemonNotFound
	}
	stored, has, err := s.store.GetDetail(ctx, id)
	if err != nil {
		return DetailResult{}, err
	}
	switch {
	case !has:
		stored, err = s.await(ctx, id)
		if err != nil {
			return DetailResult{}, err
		}
	case s.clock.Now().Sub(time.UnixMilli(stored.FetchedAt)) >= DetailTTL:
		s.refreshInBackground(id)
	}
	return s.detailResult(ctx, rec, stored)
}

// detailResult builds the response: stored payload + image URLs from the pokemon
// table + evolution nodes enriched with images and types. Nodes whose id is
// not in the catalog keep their name and get the placeholder and no types.
//
// Payload trong DB không chứa URL ảnh. URL ghép lúc trả lời, nên ảnh vừa tải xong là response đổi theo ngay.
func (s *Service) detailResult(ctx context.Context, rec db.PokemonRecord, stored db.DetailRecord) (DetailResult, error) {
	var d pokeapi.Detail
	if err := json.Unmarshal([]byte(stored.Payload), &d); err != nil {
		return DetailResult{}, fmt.Errorf("decode stored detail %d: %w", rec.ID, err)
	}
	img, thumb := s.imageURLs(rec.ListedPokemon)
	fetched := time.UnixMilli(stored.FetchedAt)
	if stored.FetchedAt <= 0 {
		fetched = s.clock.Now() // never answer with the zero time
	}
	cache := map[int]db.ListedPokemon{}
	chain, err := s.evolution(ctx, d.EvolutionChain, cache)
	if err != nil {
		return DetailResult{}, err
	}
	return DetailResult{
		ID: rec.ID, Name: rec.Name, ImageURL: img, ThumbnailURL: thumb,
		HeightDecimeters: d.HeightDecimeters, WeightHectograms: d.WeightHectograms, BaseExperience: d.BaseExperience,
		Types: nonNil(d.Types), Abilities: nonNil(d.Abilities), Stats: nonNil(d.Stats),
		EvolutionChain: chain,
		FetchedAt:      text.ISOTime(fetched),
	}, nil
}

func (s *Service) evolution(ctx context.Context, n pokeapi.EvolutionNode, cache map[int]db.ListedPokemon) (Evolution, error) {
	row, ok := cache[n.Pokemon.ID]
	if !ok {
		rec, found, err := s.store.FindPokemon(ctx, int64(n.Pokemon.ID))
		if err != nil {
			return Evolution{}, err
		}
		row = rec.ListedPokemon
		if !found {
			row = db.ListedPokemon{ID: int64(n.Pokemon.ID), Types: "[]", ImageStatus: "pending"}
		}
		cache[n.Pokemon.ID] = row
	}
	img, thumb := s.imageURLs(row)
	v := Evolution{
		Pokemon:   Item{ID: row.ID, Name: n.Pokemon.Name, ImageURL: img, ThumbnailURL: thumb, Types: parseTypes(row.Types)},
		Condition: n.Condition,
		EvolvesTo: make([]Evolution, 0, len(n.EvolvesTo)),
	}
	for _, c := range n.EvolvesTo {
		cv, err := s.evolution(ctx, c, cache)
		if err != nil {
			return Evolution{}, err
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
