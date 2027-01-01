package heartbeat

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Handler serves POST /v1/heartbeat.
type Handler struct {
	svc  *Service
	auth auth.Authenticator
	log  *slog.Logger
}

// NewHandler builds the handler.
func NewHandler(svc *Service, a auth.Authenticator, log *slog.Logger) *Handler {
	return &Handler{svc: svc, auth: a, log: log}
}

// Register adds the route to mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/heartbeat", h.post)
}

// optionalUser returns the user of a valid Bearer token. No token, a bad or
// expired one, or even an auth backend error all mean anonymous: a heartbeat
// must never make the app sign the user out (api.md §11.1).
func (h *Handler) optionalUser(r *http.Request) string {
	token := auth.BearerToken(r)
	if token == "" {
		return ""
	}
	p, err := h.auth.Authenticate(r.Context(), token)
	if err != nil {
		if !errors.Is(err, auth.ErrUnauthorized) {
			h.log.WarnContext(r.Context(), "heartbeat: authenticate failed, treated as anonymous", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		}
		return ""
	}
	auth.SetRequestUser(r.Context(), p.UserID)
	return p.UserID
}

func (h *Handler) post(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var rep Report
	if !httpx.DecodeJSON(w, r, &rep) {
		return
	}
	in, bad := rep.Validate()
	if len(bad) > 0 {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{Code: httpx.CodeInvalidBody, Message: "Invalid heartbeat", Fields: bad})
		return
	}
	if err := h.svc.Record(r.Context(), in, h.optionalUser(r)); err != nil {
		h.log.ErrorContext(r.Context(), "record heartbeat failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
