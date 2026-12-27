package auth

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Kiểu riêng làm khóa để không đụng khóa của package khác trong cùng context.
type ctxKey struct{}

// PrincipalFrom returns the authenticated caller set by Require.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// Authenticator is what the middleware needs (implemented by *Service).
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (Principal, error)
}

// BearerToken extracts the token of an "Authorization: Bearer <token>" header.
func BearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func noStore(w http.ResponseWriter) { w.Header().Set("Cache-Control", "no-store") }

func writeUnauthorized(w http.ResponseWriter, r *http.Request, code, message string) {
	noStore(w)
	w.Header().Set("WWW-Authenticate", "Bearer")
	httpx.WriteError(w, r, http.StatusUnauthorized, code, message)
}

// Unauthorized writes 401 unauthorized with WWW-Authenticate.
func Unauthorized(w http.ResponseWriter, r *http.Request) {
	writeUnauthorized(w, r, httpx.CodeUnauthorized, "Missing or invalid token")
}

// Seen tells a middleware outside the router who the request turned out to be:
// the Principal lives in a context the middleware never sees.
type Seen struct{ UserID string }

type seenKey struct{}

// WithSeen returns ctx in which Require notes the user, and where to read it.
func WithSeen(ctx context.Context) (context.Context, *Seen) {
	s := &Seen{}
	return context.WithValue(ctx, seenKey{}, s), s
}

// Saw notes userID; for handlers that check a token themselves (heartbeat).
func Saw(ctx context.Context, userID string) {
	if s, ok := ctx.Value(seenKey{}).(*Seen); ok {
		s.UserID = userID
	}
}

// Require wraps next so it only runs for a valid access token and finds the
// Principal in its context. Otherwise it answers 401 token_expired (refresh and
// retry) or 401 unauthorized, both with WWW-Authenticate.
//
// "Interceptor" cho route cần đăng nhập. App phân biệt hai loại 401 bằng error.code:
//
//	token_expired -> gọi refresh rồi gửi lại request
//	unauthorized  -> xóa session trong máy, về màn đăng nhập
func Require(a Authenticator, log *slog.Logger, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := a.Authenticate(r.Context(), BearerToken(r))
		switch {
		case errors.Is(err, ErrTokenExpired):
			writeUnauthorized(w, r, httpx.CodeTokenExpired, "Access token expired")
			return
		case errors.Is(err, ErrUnauthorized):
			Unauthorized(w, r)
			return
		case err != nil:
			log.ErrorContext(r.Context(), "authenticate failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
			noStore(w)
			httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
			return
		}
		Saw(r.Context(), p.UserID)
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, p)))
	}
}

// Optional is Require for routes that also answer anonymous callers: without an
// Authorization header next runs with no Principal; with one, the token must be
// valid (a bad or expired one is 401, so the app refreshes and retries).
//
// Cho endpoint "không đăng nhập cũng được": không gửi token thì là khách, đã gửi thì token phải đúng.
func Optional(a Authenticator, log *slog.Logger, next http.HandlerFunc) http.HandlerFunc {
	required := Require(a, log, next)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			next(w, r)
			return
		}
		required(w, r)
	}
}

// Handler serves /v1/me* and /v1/auth/*.
type Handler struct {
	svc *Service
	log *slog.Logger
}

// NewHandler builds the handler.
func NewHandler(svc *Service, log *slog.Logger) *Handler { return &Handler{svc: svc, log: log} }

// Register adds the routes to mux.
//
// Đọc nhanh hàm này là biết mọi endpoint của package. Route bọc trong req(...) cần access token.
func (h *Handler) Register(mux *http.ServeMux) {
	req := func(f http.HandlerFunc) http.HandlerFunc { return Require(h.svc, h.log, f) }
	mux.HandleFunc("POST /v1/auth/logout", h.logout)
	mux.HandleFunc("POST /v1/auth/google", h.google)
	mux.HandleFunc("POST /v1/auth/refresh", h.refresh)
	mux.HandleFunc("DELETE /v1/me", req(h.deleteMe))
	mux.HandleFunc("GET /v1/me", req(h.me))
	mux.HandleFunc("PATCH /v1/me", req(h.patchMe))
	mux.HandleFunc("GET /v1/me/sessions", req(h.sessions))
	mux.HandleFunc("DELETE /v1/me/sessions/{id}", req(h.deleteSession))
}

// Fail logs an unexpected error and writes 500 (shared with other auth handlers).
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	h.log.ErrorContext(r.Context(), what+" failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	noStore(w)
	httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
}

// refreshBody is the request of /v1/auth/refresh and /v1/auth/logout.
type refreshBody struct {
	RefreshToken string `json:"refreshToken"`
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var body refreshBody
	// Always 204, whatever the body is (api.md §4.9): a body that cannot be
	// read just leaves nothing to delete.
	if err := json.NewDecoder(r.Body).Decode(&body); err == nil {
		if err := h.svc.Logout(r.Context(), body.RefreshToken); err != nil {
			h.log.WarnContext(r.Context(), "logout failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) refresh(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var body refreshBody
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if body.RefreshToken == "" {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{Code: httpx.CodeInvalidBody, Message: "refreshToken is required", Fields: []string{"refreshToken"}})
		return
	}
	sess, err := h.svc.Refresh(r.Context(), body.RefreshToken)
	switch {
	case errors.Is(err, ErrUnauthorized):
		writeUnauthorized(w, r, httpx.CodeUnauthorized, "Invalid or expired refresh token")
	case err != nil:
		h.fail(w, r, "refresh", err)
	default:
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"session": sess})
	}
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	u, err := h.svc.Me(r.Context(), p.UserID)
	h.writeUser(w, r, u, err)
}

func (h *Handler) patchMe(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	var body struct {
		// Con trỏ để phân biệt "không gửi trường này" (nil) với "gửi chuỗi rỗng".
		DisplayName *string `json:"displayName"`
	}
	noStore(w)
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if body.DisplayName == nil {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidDisplayName, "displayName is required")
		return
	}
	u, err := h.svc.UpdateDisplayName(r.Context(), p.UserID, *body.DisplayName)
	h.writeUser(w, r, u, err)
}

func (h *Handler) writeUser(w http.ResponseWriter, r *http.Request, u UserView, err error) {
	switch {
	case errors.Is(err, ErrInvalidDisplayName):
		noStore(w)
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidDisplayName, "displayName must be 1 to 50 characters")
	case errors.Is(err, ErrUnauthorized):
		Unauthorized(w, r)
	case err != nil:
		h.fail(w, r, "account request", err)
	default:
		noStore(w)
		httpx.WriteJSON(w, http.StatusOK, u)
	}
}

func (h *Handler) sessions(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	items, err := h.svc.Sessions(r.Context(), p)
	if errors.Is(err, ErrUnauthorized) {
		Unauthorized(w, r)
		return
	}
	if err != nil {
		h.fail(w, r, "list sessions", err)
		return
	}
	noStore(w)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) deleteSession(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	err := h.svc.DeleteSession(r.Context(), p, r.PathValue("id"))
	switch {
	case errors.Is(err, ErrUnauthorized):
		Unauthorized(w, r)
	case errors.Is(err, ErrNotFound):
		noStore(w)
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "Session not found")
	case err != nil:
		h.fail(w, r, "delete session", err)
	default:
		noStore(w)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) google(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var body struct {
		IDToken string `json:"idToken"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if body.IDToken == "" {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{Code: httpx.CodeInvalidBody, Message: "idToken is required", Fields: []string{"idToken"}})
		return
	}
	// The registration and sign-in events carry the app's installation and usage session (api.md §15.4).
	ctx := httpx.WithClient(r.Context(), httpx.ClientOf(r))
	res, err := h.svc.LoginWithGoogle(ctx, body.IDToken, r.Header.Get("X-Device-Name"))
	switch {
	case errors.Is(err, ErrNotConfigured):
		httpx.WriteError(w, r, http.StatusServiceUnavailable, httpx.CodeNotReady, "Google sign-in is not configured")
	case errors.Is(err, ErrInvalidGoogleToken):
		// The reason (audience, issuer, expiry...) is logged; the ID token never is.
		h.log.WarnContext(r.Context(), "google login rejected", "requestId", httpx.RequestIDFrom(r.Context()), "reason", err.Error())
		httpx.WriteError(w, r, http.StatusUnauthorized, httpx.CodeInvalidGoogleToken, "Invalid Google ID token")
	case errors.Is(err, ErrAccountConflict):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeAccountConflict, "This email already belongs to another account")
	case err != nil:
		h.fail(w, r, "google login", err)
	default:
		httpx.WriteJSON(w, http.StatusOK, res)
	}
}

func (h *Handler) deleteMe(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	p, _ := PrincipalFrom(r.Context())
	var body struct {
		Reauth *struct {
			GoogleIDToken string `json:"googleIdToken"`
		} `json:"reauth"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if body.Reauth == nil {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{Code: httpx.CodeInvalidBody, Message: "reauth is required", Fields: []string{"reauth"}})
		return
	}
	err := h.svc.DeleteAccount(r.Context(), p, body.Reauth.GoogleIDToken)
	switch {
	case errors.Is(err, ErrNotConfigured):
		httpx.WriteError(w, r, http.StatusServiceUnavailable, httpx.CodeNotReady, "Google sign-in is not configured")
	case errors.Is(err, ErrReauthFailed):
		h.log.WarnContext(r.Context(), "reauth rejected", "requestId", httpx.RequestIDFrom(r.Context()), "reason", err.Error())
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeReauthFailed, "Re-authentication failed")
	case errors.Is(err, ErrUnauthorized):
		Unauthorized(w, r)
	case err != nil:
		h.fail(w, r, "delete account", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
