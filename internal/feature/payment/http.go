package payment

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Handler serves GET /v1/store, POST /v1/payments and GET /v1/payments/{id}.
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

// Register adds the routes to mux. All need a bearer token; only buying is
// refused by a flag (api.md §13.4): the store lists nothing of a kind that is
// off, and a payment can always be read.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/store", auth.Require(h.auth, h.log, h.store))
	mux.HandleFunc("POST /v1/payments", auth.Require(h.auth, h.log, h.create))
	mux.HandleFunc("GET /v1/payments/{id}", auth.Require(h.auth, h.log, h.get))
}

func (h *Handler) store(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	subject := flags.SubjectFrom(r)
	httpx.WriteJSON(w, http.StatusOK, StoreCatalog(
		h.flags.Enabled(r.Context(), flags.Topup, subject), h.flags.Enabled(r.Context(), flags.Subscription, subject)))
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	switch {
	case errors.Is(err, credit.ErrUnknownUser): // deleted while the access token was still valid
		auth.Unauthorized(w, r)
	case errors.Is(err, ErrUnknownProduct):
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidParameter, "unknown productId")
	case errors.Is(err, ErrPaymentNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "Payment not found")
	default:
		h.log.ErrorContext(r.Context(), what+" failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
	}
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var body struct {
		RequestID string `json:"requestId"`
		ProductID string `json:"productId"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	requestID, ok := httpx.ParseUUID(body.RequestID)
	var fields []string
	if !ok {
		fields = append(fields, "requestId")
	}
	if body.ProductID == "" {
		fields = append(fields, "productId")
	}
	if fields != nil {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{
			Code: httpx.CodeInvalidBody, Message: "requestId must be a UUID and productId is required", Fields: fields,
		})
		return
	}
	// Plans are sold from B37.
	flag := flags.Topup
	if isPlan(body.ProductID) {
		flag = flags.Subscription
	} else if _, ok := creditPack(body.ProductID); !ok {
		h.fail(w, r, "create payment", ErrUnknownProduct)
		return
	}
	flags.Require(h.flags, flag, func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFrom(r.Context())
		out, isNew, err := h.svc.Create(httpx.WithClient(r.Context(), httpx.ClientOf(r)), p.UserID, requestID, body.ProductID)
		if err != nil {
			h.fail(w, r, "create payment", err)
			return
		}
		status := http.StatusOK
		if isNew {
			status = http.StatusCreated
		}
		httpx.WriteJSON(w, status, out)
	})(w, r)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, ok := httpx.ParseUUID(r.PathValue("id"))
	if !ok {
		h.fail(w, r, "read payment", ErrPaymentNotFound)
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	v, err := h.svc.Get(r.Context(), p.UserID, id)
	if err != nil {
		h.fail(w, r, "read payment", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]View{"payment": v})
}
