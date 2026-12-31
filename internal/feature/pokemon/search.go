package pokemon

import (
	"context"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/search"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Search parameter bounds (api.md §3.3).
const (
	defaultSearchLimit = 20
	maxSearchLimit     = 50
)

// ErrInvalidQuery means q is empty or too long after normalisation.
var ErrInvalidQuery = errors.New("pokemon: invalid search query")

// SearchResult is the GET /v1/pokemon/search response (api.md §3.3).
type SearchResult struct {
	Query string `json:"query"` // the normalised query
	Items []Item `json:"items"`
}

// rebuildIndex reads the visible catalog and swaps in a fresh search index.
func (s *Service) rebuildIndex(ctx context.Context) (*search.Index, error) {
	rows, _, err := s.store.ListVisible(ctx, 0, 1<<30)
	if err != nil {
		return nil, fmt.Errorf("build search index: %w", err)
	}
	entries := make([]search.Entry, len(rows))
	for i, r := range rows {
		entries[i] = search.Entry{ID: r.ID, Name: r.Name, Position: i}
	}
	idx := search.NewIndex(entries)
	s.index.Store(idx)
	return idx, nil
}

// Search returns the best matches for q (design.md §6) in the shape of list
// items. ErrInvalidQuery for a bad q, ErrNotReady before the first sync.
func (s *Service) Search(ctx context.Context, q string, limit int) (SearchResult, error) {
	norm, ok := search.Normalize(q)
	if !ok {
		return SearchResult{}, ErrInvalidQuery
	}
	idx := s.index.Load()
	if idx == nil || idx.Len() == 0 {
		var err error
		if idx, err = s.rebuildIndex(ctx); err != nil {
			return SearchResult{}, err
		}
		if idx.Len() == 0 {
			if _, synced, err := s.store.CatalogSyncedAt(ctx); err != nil {
				return SearchResult{}, err
			} else if !synced {
				return SearchResult{}, ErrNotReady
			}
		}
	}
	// Index trong RAM chỉ trả id theo thứ tự điểm; ảnh và types lấy từ DB để luôn là dữ liệu mới nhất.
	hits := idx.Search(norm, limit)
	items := make([]Item, 0, len(hits))
	for _, h := range hits {
		rec, found, err := s.store.FindPokemon(ctx, h.ID)
		if err != nil {
			return SearchResult{}, err
		}
		if !found || !rec.Visible {
			continue // vanished since the index was built
		}
		items = append(items, s.item(rec.ListedPokemon))
	}
	return SearchResult{Query: norm, Items: items}, nil
}

func (s *Service) item(r db.ListedPokemon) Item {
	img, thumb := s.imageURLs(r)
	return Item{ID: r.ID, Name: r.Name, ImageURL: img, ThumbnailURL: thumb, Types: parseTypes(r.Types)}
}

// ItemOf builds the list-style item (with image URLs) of a catalog row, for
// other features that show Pokémon (favourites).
func (s *Service) ItemOf(r db.ListedPokemon) Item { return s.item(r) }
