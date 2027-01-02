package pokemon

// Đồng bộ danh mục từ PokeAPI; sync_job.go gọi định kỳ.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// SyncCatalog fetches the whole catalog from PokeAPI and stores it in one
// transaction (see db.ApplyCatalog). An empty answer is rejected so a faulty
// upstream can never hide the entire catalog.
//
// (s *Service) đứng trước tên hàm là "receiver", tức `this`. Go không có class, hàm gắn vào struct theo cách này.
func (s *Service) SyncCatalog(ctx context.Context) error {
	items, err := s.catalog.ListPokemon(ctx)
	if err != nil {
		return fmt.Errorf("fetch catalog: %w", err)
	}
	if len(items) == 0 {
		return errors.New("fetch catalog: PokeAPI returned no items")
	}
	rows := make([]db.CatalogItem, len(items))
	for i, it := range items {
		rows[i] = db.CatalogItem{ID: int64(it.ID), Name: it.Name}
	}
	if err := s.store.ApplyCatalog(ctx, rows, s.clock.Now().UnixMilli()); err != nil {
		return fmt.Errorf("store catalog: %w", err)
	}
	s.log.InfoContext(ctx, "catalog synced", "items", len(rows))
	if _, err := s.rebuildIndex(ctx); err != nil {
		s.log.ErrorContext(ctx, "search index rebuild failed, keeping the old index", "error", err)
	}
	return nil
}

// CatalogDue reports whether the catalog was never synced or the last sync is
// older than maxAge.
func (s *Service) CatalogDue(ctx context.Context, maxAge time.Duration) (bool, error) {
	millis, ok, err := s.store.CatalogSyncedAt(ctx)
	if err != nil {
		return false, fmt.Errorf("catalog sync time: %w", err)
	}
	if !ok {
		return true, nil
	}
	return s.clock.Now().Sub(time.UnixMilli(millis)) >= maxAge, nil
}
