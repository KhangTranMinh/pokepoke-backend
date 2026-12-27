package push

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

const tokenPath = "/v1/me/devices/{installationId}/push-token" //nolint:gosec // a path, not a credential

// Handler serves the token endpoints of api.md §21.4.
type Handler struct {
	tokens *Tokens
	auth   auth.Authenticator
	log    *slog.Logger
}

// NewHandler builds the handler.
func NewHandler(t *Tokens, a auth.Authenticator, log *slog.Logger) *Handler {
	return &Handler{tokens: t, auth: a, log: log}
}

// Register adds the routes.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("PUT "+tokenPath, auth.Require(h.auth, h.log, h.put))
	mux.HandleFunc("DELETE "+tokenPath, auth.Require(h.auth, h.log, h.delete))
}

// installation is the path id, which has to be the X-Installation-Id of the
// request. false = it has answered.
func installation(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, ok := httpx.ParseUUID(r.PathValue("installationId"))
	if !ok || id != httpx.InstallationID(r) {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{Code: httpx.CodeInvalidParameter,
			Message: "installationId must be the UUID sent in X-Installation-Id", Fields: []string{"installationId"}})
		return "", false
	}
	return id, true
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, ErrNoSession) {
		auth.Unauthorized(w, r)
		return
	}
	h.log.ErrorContext(r.Context(), "push token failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
}

func (h *Handler) put(w http.ResponseWriter, r *http.Request) {
	id, ok := installation(w, r)
	if !ok {
		return
	}
	// Only Android gets pushes (no paid Apple account).
	if r.Header.Get(appconfig.HeaderPlatform) != platformOfDevices {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{Code: httpx.CodeInvalidParameter,
			Message: "push tokens are for Android only", Fields: []string{appconfig.HeaderPlatform}})
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if !validToken(body.Token) {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{Code: httpx.CodeInvalidBody,
			Message: "token is missing or not a registration token", Fields: []string{"token"}})
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	if err := h.tokens.Register(r.Context(), Registration{UserID: p.UserID, SessionID: p.SessionID, InstallationID: id, Token: body.Token}); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := installation(w, r)
	if !ok {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	if err := h.tokens.Unregister(r.Context(), p.UserID, id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
