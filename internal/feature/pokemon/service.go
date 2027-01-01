// Package pokemon holds the catalog use cases (docs/design.md §5.1): syncing the
// catalog from PokeAPI, the periodic sync job and the paginated list endpoint.
package pokemon

// Tầng nghiệp vụ (UseCase + Repository). Package này là tính năng mẫu để đọc trước, theo thứ tự:
//   http.go     nhận HTTP, kiểm tham số, đổi lỗi thành mã HTTP
//   service.go  sync danh mục + list
//   detail.go   chi tiết một con, có cache; detail_refresh.go gọi PokeAPI (phần khó nhất)
//   search.go   tìm gần đúng;  job.go + warmup.go  việc chạy nền

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/search"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// ErrNotReady means the catalog has never been synced, so there is nothing to list.
var ErrNotReady = errors.New("pokemon: catalog not synced yet")

// Image statuses stored in pokemon.image_status.
const imageCached = "cached"

// Upstream is the part of the PokeAPI client the service needs (*pokeapi.Client).
//
// Interface khai báo ở phía DÙNG, chỉ gồm hàm mà service cần. *pokeapi.Client và *db.DB tự khớp,
// còn test đưa bản giả vào nên không cần mạng.
type Upstream interface {
	ListPokemon(ctx context.Context) ([]pokeapi.ListItem, error)
	FetchDetail(ctx context.Context, id int) (pokeapi.Detail, error)
}

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	ApplyCatalog(ctx context.Context, items []db.CatalogItem, nowMillis int64) error
	CatalogSyncedAt(ctx context.Context) (millis int64, ok bool, err error)
	ListVisible(ctx context.Context, offset, limit int) ([]db.ListedPokemon, int, error)
	FindPokemon(ctx context.Context, id int64) (db.PokemonRecord, bool, error)
	GetDetail(ctx context.Context, id int64) (db.DetailRecord, bool, error)
	SaveDetail(ctx context.Context, id int64, payload string, fetchedAt int64, typesJSON string) error
	MissingDetailIDs(ctx context.Context) ([]int64, error)
	CatalogSynced(ctx context.Context) (bool, error)
	AdminCatalogStats(ctx context.Context) (db.CatalogStats, error)
}

// Item is one entry of the list response (api.md §3.1).
type Item struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	ImageURL     string   `json:"imageUrl"`
	ThumbnailURL string   `json:"thumbnailUrl"`
	Types        []string `json:"types"`
}

// ListPage is the list response (api.md §3.1).
type ListPage struct {
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
	Total  int    `json:"total"`
	Items  []Item `json:"items"`
}

// Service implements the catalog use cases.
//
// index dùng atomic.Pointer: job sync thay cả index mới trong khi nhiều request đang đọc index cũ, không cần khóa.
type Service struct {
	store        Store
	catalog      Upstream
	clock        clock.Clock
	log          *slog.Logger
	imageBaseURL string // PUBLIC_IMAGE_BASE_URL without trailing slash
	bg           background
	index        atomic.Pointer[search.Index] // rebuilt after every catalog sync
}

// NewService builds the service. imageBaseURL is PUBLIC_IMAGE_BASE_URL. Call
// Close before closing the store: it stops and waits for background work.
func NewService(store Store, up Upstream, clk clock.Clock, imageBaseURL string, log *slog.Logger) *Service {
	s := &Service{store: store, catalog: up, clock: clk, log: log, imageBaseURL: strings.TrimRight(imageBaseURL, "/")}
	s.bg.init()
	return s
}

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

// imageURLs always point at this server (design.md §5.3): the cached files, or
// the placeholder while the image is pending / missing. Never empty.
func (s *Service) imageURLs(r db.ListedPokemon) (image, thumb string) {
	return ImageURLs(s.imageBaseURL, r.ID, r.ImageStatus)
}

// ImageURLs builds the image and thumbnail URLs of a Pokémon from
// PUBLIC_IMAGE_BASE_URL (no trailing slash) and its image_status; the push job
// reuses it so notifications carry the same thumbnail as the list endpoint.
//
// Server không trả null cho ảnh: chưa tải xong thì trả ảnh placeholder. Tải xong, URL đổi sang ảnh thật,
// nên thư viện ảnh trong app (Coil / Glide) tự coi là ảnh mới và không dính cache cũ.
func ImageURLs(baseURL string, id int64, imageStatus string) (image, thumb string) {
	if imageStatus == imageCached {
		return fmt.Sprintf("%s/artwork/%d.png", baseURL, id), fmt.Sprintf("%s/thumb/%d.png", baseURL, id)
	}
	p := baseURL + "/placeholder.png"
	return p, p
}

// parseTypes decodes pokemon.types; anything malformed degrades to [] so the
// JSON field is always an array.
func parseTypes(raw string) []string {
	types := []string{}
	if err := json.Unmarshal([]byte(raw), &types); err != nil || types == nil {
		return []string{}
	}
	return types
}
