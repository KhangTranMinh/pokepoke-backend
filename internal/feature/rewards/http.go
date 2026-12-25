package rewards

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Handler serves GET /v1/rewards.
type Handler struct {
	svc   *Service
	auth  auth.Authenticator
	flags flags.Checker
	log   *slog.Logger
}

// NewHandler builds the handler.
func NewHandler(svc *Service, a auth.Authenticator, f flags.Checker, log *slog.Logger) *Handler {
	return &Handler{svc: svc, auth: a, flags: f, log: log}
}

// Register adds the route to mux: a bearer token first, then the rewards flag
// for that user.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/rewards", auth.Require(h.auth, h.log, flags.Require(h.flags, flags.Rewards, h.list)))
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, _ := auth.PrincipalFrom(r.Context())
	list, err := h.svc.List(r.Context(), p.UserID)
	switch {
	case errors.Is(err, credit.ErrUnknownUser): // deleted while the access token was still valid
		auth.Unauthorized(w, r)
	case err != nil:
		h.log.ErrorContext(r.Context(), "list rewards failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
	default:
		httpx.WriteJSON(w, http.StatusOK, list)
	}
}
