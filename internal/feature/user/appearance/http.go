package appearance

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Handler serves GET and PUT /v1/me/appearance.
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

// Register adds the routes to mux. Both need a bearer token; only changing is
// refused by the appearance flag (api.md §13.4).
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/me/appearance", auth.Require(h.auth, h.log, h.get))
	mux.HandleFunc("PUT /v1/me/appearance", auth.Require(h.auth, h.log, flags.Require(h.flags, flags.Appearance, h.put)))
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, _ := auth.PrincipalFrom(r.Context())
	view, err := h.svc.Get(r.Context(), p.UserID)
	h.answer(w, r, "read appearance", view, err)
}

// parseChoice reads the four fields of selected (api.md §20.2). All must be
// there, null for the default; bad lists those that are not acceptable.
func parseChoice(body map[string]json.RawMessage) (a db.Appearance, bad []string) {
	if raw, ok := body["avatarPokemonId"]; !ok {
		bad = append(bad, "avatarPokemonId")
	} else {
		var id *int64
		if json.Unmarshal(raw, &id) != nil || (id != nil && *id < 1) {
			bad = append(bad, "avatarPokemonId")
		} else if id != nil {
			a.AvatarPokemonID = *id
		}
	}
	for _, f := range []struct {
		name    string
		options []Option
		into    *string
	}{{"frameId", catalog.Frames, &a.FrameID}, {"themeId", catalog.Themes, &a.ThemeID}, {"iconId", catalog.Icons, &a.IconID}} {
		raw, ok := body[f.name]
		var id *string
		if !ok || json.Unmarshal(raw, &id) != nil {
			bad = append(bad, f.name)
			continue
		}
		if id == nil {
			continue
		}
		if _, known := requiredPlan(f.options, *id); !known {
			bad = append(bad, f.name)
			continue
		}
		*f.into = *id
	}
	return a, bad
}

func (h *Handler) put(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var body map[string]json.RawMessage
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	next, bad := parseChoice(body)
	if bad != nil {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{
			Code: httpx.CodeInvalidBody, Message: "avatarPokemonId, frameId, themeId and iconId are all required, null or a known id", Fields: bad,
		})
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	view, err := h.svc.Put(r.Context(), p.UserID, next)
	h.answer(w, r, "change appearance", view, err)
}

func (h *Handler) answer(w http.ResponseWriter, r *http.Request, what string, view View, err error) {
	var need *PlanRequiredError
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusOK, view)
	case errors.Is(err, credit.ErrUnknownUser): // deleted while the access token was still valid
		auth.Unauthorized(w, r)
	case errors.Is(err, ErrPokemonNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodePokemonNotFound, "Pokemon not found")
	case errors.As(err, &need):
		httpx.WriteErrorDetail(w, r, http.StatusForbidden, httpx.ErrorDetail{
			Code: httpx.CodePlanRequired, Message: "A bigger plan is needed", RequiredPlan: need.Plan,
		})
	default:
		h.log.ErrorContext(r.Context(), what+" failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
	}
}
