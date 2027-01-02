// Package pokemon holds the catalog use cases (docs/design.md §5.1): syncing the
// catalog from PokeAPI, the periodic sync job and the paginated list endpoint.
package pokemon

// Tầng nghiệp vụ (UseCase + Repository). Package này là tính năng mẫu để đọc trước, theo thứ tự:
//   http.go            nhận HTTP, kiểm tham số, đổi lỗi thành mã HTTP
//   service.go         khai báo Service; các hàm của nó nằm ở service_<việc>.go
//   service_list.go    danh sách;  service_search.go  tìm gần đúng (thuật toán ở fuzzy/)
//   service_detail.go  chi tiết một con, có cache; service_detail_refresh.go gọi PokeAPI (phần khó nhất)
//   sync_job.go        chạy nền: gọi service_sync.go rồi service_warmup.go

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/fuzzy"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// ErrNotReady means the catalog has never been synced, so there is nothing to list.
var ErrNotReady = errors.New("pokemon: catalog not synced yet")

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
	index        atomic.Pointer[fuzzy.Index] // rebuilt after every catalog sync
}

// NewService builds the service. imageBaseURL is PUBLIC_IMAGE_BASE_URL. Call
// Close before closing the store: it stops and waits for background work.
func NewService(store Store, up Upstream, clk clock.Clock, imageBaseURL string, log *slog.Logger) *Service {
	s := &Service{store: store, catalog: up, clock: clk, log: log, imageBaseURL: strings.TrimRight(imageBaseURL, "/")}
	s.bg.init()
	return s
}
