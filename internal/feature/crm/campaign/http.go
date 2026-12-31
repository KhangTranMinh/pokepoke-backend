package campaign

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

const (
	messagesPath    = "/v1/me/inapp-messages"
	preferencesPath = "/v1/me/message-preferences"
)

// Handler serves api.md §21.1–§21.3.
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

// Register adds the routes. The flag does not refuse them: off, the list is
// empty (api.md §13.4).
func (h *Handler) Register(mux *http.ServeMux) {
	req := func(f http.HandlerFunc) http.HandlerFunc {
		return auth.Require(h.auth, h.log, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			f(w, r)
		})
	}
	mux.HandleFunc("GET "+messagesPath, req(h.list))
	mux.HandleFunc("POST "+messagesPath+"/{id}/actions", req(h.act))
	mux.HandleFunc("GET "+preferencesPath, req(h.preferences))
	mux.HandleFunc("PUT "+preferencesPath, req(h.setPreferences))
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "Not found")
	case errors.Is(err, ErrUnknownUser):
		auth.Unauthorized(w, r)
	default:
		h.log.ErrorContext(r.Context(), "in-app messages failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
	}
}

func userOf(r *http.Request) string {
	p, _ := auth.PrincipalFrom(r.Context())
	return p.UserID
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	items := []Message{}
	if h.flags.Enabled(r.Context(), flags.InAppMessage, flags.SubjectFrom(r)) {
		var err error
		if items, err = h.svc.Messages(r.Context(), userOf(r)); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) act(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action string `json:"action"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if !slices.Contains([]string{Shown, Clicked, Dismissed}, body.Action) {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{Code: httpx.CodeInvalidBody,
			Message: "action must be shown, clicked or dismissed", Fields: []string{"action"}})
		return
	}
	id, ok := httpx.ParseUUID(r.PathValue("id"))
	if !ok {
		h.fail(w, r, ErrNotFound)
		return
	}
	if err := h.svc.RecordAction(r.Context(), userOf(r), id, body.Action, httpx.ClientOf(r)); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type preferencesBody struct {
	Promotions *bool `json:"promotions"`
}

func (h *Handler) preferences(w http.ResponseWriter, r *http.Request) {
	on, err := h.svc.Promotions(r.Context(), userOf(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, preferencesBody{&on})
}

func (h *Handler) setPreferences(w http.ResponseWriter, r *http.Request) {
	var body preferencesBody
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if body.Promotions == nil {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{Code: httpx.CodeInvalidBody,
			Message: "promotions is required", Fields: []string{"promotions"}})
		return
	}
	if err := h.svc.SetPromotions(r.Context(), userOf(r), *body.Promotions); err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}
