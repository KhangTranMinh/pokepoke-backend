package favourite

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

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
