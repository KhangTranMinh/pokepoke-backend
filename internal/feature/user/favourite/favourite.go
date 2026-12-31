// Package favourite implements the user's favourite Pokémon (docs/api.md §6,
// docs/design.md §8): the server is the source of truth, PUT / DELETE are
// idempotent, the list is newest first.
package favourite

// Tính năng nhỏ nhất có đủ handler + service + store trong MỘT file: đọc sau internal/feature/pokemon để thấy trọn một luồng
// có đăng nhập. Muốn thêm tính năng mới thì bắt chước file này.
//
// Idempotent = gọi một lần hay nhiều lần kết quả như nhau. Nhờ vậy app có thể cập nhật UI trước (optimistic)
// và retry thoải mái khi mạng chập chờn.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

// MaxFavourites is the per-user limit (design.md §8).
const MaxFavourites = 2000

// Errors mapped to api.md §7 codes.
var (
	ErrPokemonNotFound = errors.New("favourite: pokemon not found")
	ErrLimitReached    = errors.New("favourite: limit reached")
)

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	GetUser(ctx context.Context, id string) (db.User, bool, error)
	FindPokemon(ctx context.Context, id int64) (db.PokemonRecord, bool, error)
	AddFavourite(ctx context.Context, userID string, pokemonID, nowMillis int64, limit int) error
	RemoveFavourite(ctx context.Context, userID string, pokemonID int64) error
	ListFavourites(ctx context.Context, userID string) ([]db.FavouriteRow, error)
}

// ItemBuilder turns a catalog row into a list item with image URLs (*pokemon.Service).
type ItemBuilder interface {
	ItemOf(r db.ListedPokemon) pokemon.Item
}

// Entry is one favourite in the list response.
type Entry struct {
	Pokemon pokemon.Item `json:"pokemon"`
	AddedAt string       `json:"addedAt"`
}

// Service implements the favourite use cases.
type Service struct {
	store Store
	items ItemBuilder
	clock clock.Clock
	limit int
}

// NewService builds the service with the default limit.
func NewService(store Store, items ItemBuilder, clk clock.Clock) *Service {
	return &Service{store: store, items: items, clock: clk, limit: MaxFavourites}
}

// requireUser is auth.ErrUnauthorized if the user of a still-valid access token
// has been deleted (access tokens are not checked against the database).
func (s *Service) requireUser(ctx context.Context, userID string) error {
	_, ok, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	if !ok {
		return auth.ErrUnauthorized
	}
	return nil
}

// Add makes pokemonID a favourite (no-op if it already is; added_at is kept).
// Unknown or hidden ids are ErrPokemonNotFound, the 2,001st is ErrLimitReached.
func (s *Service) Add(ctx context.Context, userID string, pokemonID int64) error {
	if err := s.requireUser(ctx, userID); err != nil {
		return err
	}
	rec, ok, err := s.store.FindPokemon(ctx, pokemonID)
	if err != nil {
		return err
	}
	if !ok || !rec.Visible {
		return ErrPokemonNotFound
	}
	if err := s.store.AddFavourite(ctx, userID, pokemonID, s.clock.Now().UnixMilli(), s.limit); err != nil {
		if errors.Is(err, db.ErrFavouriteLimit) {
			return ErrLimitReached
		}
		// The user may have been deleted since the check above (foreign key).
		if uerr := s.requireUser(ctx, userID); errors.Is(uerr, auth.ErrUnauthorized) {
			return uerr
		}
		return err
	}
	return nil
}

// Remove deletes a favourite; removing one that is not there succeeds.
func (s *Service) Remove(ctx context.Context, userID string, pokemonID int64) error {
	if err := s.requireUser(ctx, userID); err != nil {
		return err
	}
	return s.store.RemoveFavourite(ctx, userID, pokemonID)
}

// List returns the user's favourites, newest first. Pokémon that later left
// the catalog are still listed (their rows are kept).
func (s *Service) List(ctx context.Context, userID string) ([]Entry, error) {
	if err := s.requireUser(ctx, userID); err != nil {
		return nil, err
	}
	rows, err := s.store.ListFavourites(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, len(rows))
	for i, r := range rows {
		out[i] = Entry{Pokemon: s.items.ItemOf(r.ListedPokemon), AddedAt: text.ISOMillis(r.AddedAt)}
	}
	return out, nil
}

// Handler serves /v1/me/favourites*.
type Handler struct {
	svc  *Service
	auth auth.Authenticator
	log  *slog.Logger
}

// NewHandler builds the handler; every route requires a bearer token.
func NewHandler(svc *Service, a auth.Authenticator, log *slog.Logger) *Handler {
	return &Handler{svc: svc, auth: a, log: log}
}

// Register adds the routes to mux.
//
// {pokemonId} là path param, đọc bằng r.PathValue (như @Path của Retrofit nhưng ở đầu nhận).
func (h *Handler) Register(mux *http.ServeMux) {
	req := func(f http.HandlerFunc) http.HandlerFunc { return auth.Require(h.auth, h.log, f) }
	mux.HandleFunc("GET /v1/me/favourites", req(h.list))
	mux.HandleFunc("PUT /v1/me/favourites/{pokemonId}", req(h.put))
	mux.HandleFunc("DELETE /v1/me/favourites/{pokemonId}", req(h.delete))
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	if errors.Is(err, auth.ErrUnauthorized) {
		auth.Unauthorized(w, r)
		return
	}
	h.log.ErrorContext(r.Context(), what+" failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, _ := auth.PrincipalFrom(r.Context())
	items, err := h.svc.List(r.Context(), p.UserID)
	if err != nil {
		h.fail(w, r, "list favourites", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

// pokemonID parses the path id; ok is false (and 400 written) if invalid.
func pokemonID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := r.PathValue("pokemonId")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 1 || raw[0] == '+' {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidParameter, "pokemonId must be a positive integer")
		return 0, false
	}
	return id, true
}

func (h *Handler) put(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, ok := pokemonID(w, r)
	if !ok {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	switch err := h.svc.Add(r.Context(), p.UserID, id); {
	case errors.Is(err, ErrPokemonNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodePokemonNotFound, "Pokemon not found")
	case errors.Is(err, ErrLimitReached):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeFavouriteLimitReached, "Favourite limit reached")
	case err != nil:
		h.fail(w, r, "add favourite", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, ok := pokemonID(w, r)
	if !ok {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	if err := h.svc.Remove(r.Context(), p.UserID, id); err != nil {
		h.fail(w, r, "remove favourite", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
