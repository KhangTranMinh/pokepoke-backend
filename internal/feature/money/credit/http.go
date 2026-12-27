package credit

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Handler serves GET /v1/me/credit and /v1/me/credit/entries. The
// credit_balance feature flag only hides the balance in the apps, so neither
// route checks it (api.md §13.4).
type Handler struct {
	svc  *Service
	auth auth.Authenticator
	log  *slog.Logger
}

// NewHandler builds the handler; both routes require a bearer token.
func NewHandler(svc *Service, a auth.Authenticator, log *slog.Logger) *Handler {
	return &Handler{svc: svc, auth: a, log: log}
}

// Register adds the routes to mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/me/credit", auth.Require(h.auth, h.log, h.balance))
	mux.HandleFunc("GET /v1/me/credit/entries", auth.Require(h.auth, h.log, h.entries))
}

type balanceBody struct {
	Balance   int64  `json:"balance"`
	UpdatedAt string `json:"updatedAt"`
}

type entryBody struct {
	ID           int64  `json:"id"`
	Amount       int64  `json:"amount"`
	BalanceAfter int64  `json:"balanceAfter"`
	Reason       string `json:"reason"`
	CreatedAt    string `json:"createdAt"`
}

type entriesBody struct {
	Items      []entryBody `json:"items"`
	NextCursor *string     `json:"nextCursor"`
}

func isoTime(ms int64) string { return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05Z") }

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	// The account was deleted while its access token was still valid.
	if errors.Is(err, ErrUnknownUser) {
		auth.Unauthorized(w, r)
		return
	}
	h.log.ErrorContext(r.Context(), what+" failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
}

func (h *Handler) balance(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, _ := auth.PrincipalFrom(r.Context())
	a, err := h.svc.Balance(r.Context(), p.UserID)
	if err != nil {
		h.fail(w, r, "read credit", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, balanceBody{Balance: a.Balance, UpdatedAt: isoTime(a.UpdatedAt)})
}

func (h *Handler) entries(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	before, limit, ok := httpx.PageParams(w, r)
	if !ok {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	rows, next, err := h.svc.Entries(r.Context(), p.UserID, before, limit)
	if err != nil {
		h.fail(w, r, "list credit entries", err)
		return
	}
	out := entriesBody{Items: make([]entryBody, len(rows))}
	for i, e := range rows {
		out.Items[i] = entryBody{ID: e.ID, Amount: e.Amount, BalanceAfter: e.BalanceAfter, Reason: e.Reason, CreatedAt: isoTime(e.CreatedAt)}
	}
	if next > 0 {
		c := httpx.Cursor(next)
		out.NextCursor = &c
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
