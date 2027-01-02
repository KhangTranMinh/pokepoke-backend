package pokemon

import (
	"context"
	"fmt"
)

// ListPage is the list response (api.md §3.1).
type ListPage struct {
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
	Total  int    `json:"total"`
	Items  []Item `json:"items"`
}

// List returns one page of the visible catalog ordered by PokeAPI position.
// offset and limit must already be validated. ErrNotReady before the first sync.
func (s *Service) List(ctx context.Context, offset, limit int) (ListPage, error) {
	rows, total, err := s.store.ListVisible(ctx, offset, limit)
	if err != nil {
		return ListPage{}, fmt.Errorf("list pokemon: %w", err)
	}
	if total == 0 {
		if _, ok, err := s.store.CatalogSyncedAt(ctx); err != nil {
			return ListPage{}, fmt.Errorf("list pokemon: %w", err)
		} else if !ok {
			return ListPage{}, ErrNotReady
		}
	}
	items := make([]Item, len(rows))
	for i, r := range rows {
		items[i] = s.item(r)
	}
	return ListPage{Offset: offset, Limit: limit, Total: total, Items: items}, nil
}
