package payment

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Handler serves GET /v1/payments/products, POST /v1/payments/orders, GET /v1/payments/orders/{id},
// GET /v1/payments/transactions and /v1/payments/subscription*.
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

// Register adds the routes to mux. All need a bearer token; only buying and
// changing the plan are refused by a flag (api.md §13.4): the products list
// holds nothing of a kind that is off, while orders, their history and the plan
// that was bought can always be read, canceled and resumed.
func (h *Handler) Register(mux *http.ServeMux) {
	products := auth.Require(h.auth, h.log, h.products)
	createOrder := auth.Require(h.auth, h.log, h.create)
	order := auth.Require(h.auth, h.log, h.get)
	transactions := auth.Require(h.auth, h.log, h.transactions)
	subscription := auth.Require(h.auth, h.log, h.subscription("read subscription", h.svc.Subscription))
	cancel := auth.Require(h.auth, h.log, h.subscription("cancel subscription", h.svc.CancelSubscription))
	resume := auth.Require(h.auth, h.log, h.subscription("resume subscription", h.svc.ResumeSubscription))
	planChange := auth.Require(h.auth, h.log, flags.Require(h.flags, flags.Subscription, h.planChange))

	mux.HandleFunc("GET /v1/payments/products", products)
	mux.HandleFunc("POST /v1/payments/orders", createOrder)
	mux.HandleFunc("GET /v1/payments/orders/{id}", order)
	mux.HandleFunc("GET /v1/payments/transactions", transactions)
	mux.HandleFunc("GET /v1/payments/subscription", subscription)
	mux.HandleFunc("POST /v1/payments/subscription/cancel", cancel)
	mux.HandleFunc("POST /v1/payments/subscription/resume", resume)
	mux.HandleFunc("POST /v1/payments/subscription/plan-change", planChange)

	// Đường dẫn cũ, giữ tới khi hai app đã chuyển sang /v1/payments/*; B51 xoá.
	mux.HandleFunc("GET /v1/store", products)
	mux.HandleFunc("POST /v1/payments", createOrder)
	mux.HandleFunc("GET /v1/payments/{id}", order)
	mux.HandleFunc("GET /v1/me/transactions", transactions)
	mux.HandleFunc("GET /v1/me/subscription", subscription)
	mux.HandleFunc("POST /v1/me/subscription/cancel", cancel)
	mux.HandleFunc("POST /v1/me/subscription/resume", resume)
	mux.HandleFunc("POST /v1/me/subscription/plan-change", planChange)
}

func (h *Handler) products(w http.ResponseWriter, r *http.Request) {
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
	case errors.Is(err, ErrUnknownPlan):
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidParameter, "unknown planId")
	case errors.Is(err, ErrSubscriptionExists):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeSubscriptionExists, "You already have this plan")
	case errors.Is(err, ErrNoSubscription):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeNoActiveSubscription, "No active subscription")
	case errors.Is(err, ErrPaymentRequired):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodePaymentRequired, "Buy this plan to switch to it")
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

// subscription answers with what op returns for the signed-in user.
func (h *Handler) subscription(what string, op func(context.Context, string) (Current, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		p, _ := auth.PrincipalFrom(r.Context())
		out, err := op(r.Context(), p.UserID)
		if err != nil {
			h.fail(w, r, what, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, out)
	}
}

func (h *Handler) planChange(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var body struct {
		PlanID string `json:"planId"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if body.PlanID == "" {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{
			Code: httpx.CodeInvalidBody, Message: "planId is required", Fields: []string{"planId"},
		})
		return
	}
	h.subscription("change plan", func(ctx context.Context, userID string) (Current, error) {
		return h.svc.ChangePlan(ctx, userID, body.PlanID)
	})(w, r)
}

type transactionBody struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	ProductID   string  `json:"productId"`
	AmountVND   int64   `json:"amountVnd"`
	Status      string  `json:"status"`
	FailureCode *string `json:"failureCode"`
	CardLast4   string  `json:"cardLast4"`
	Credits     *int64  `json:"credits"`
	PeriodStart *string `json:"periodStart"`
	PeriodEnd   *string `json:"periodEnd"`
	CreatedAt   string  `json:"createdAt"`
}

func newTransactionBody(t db.PaymentTransaction) transactionBody {
	optional := func(ms int64) *string {
		if ms == 0 {
			return nil
		}
		s := isoTime(ms)
		return &s
	}
	b := transactionBody{
		ID: t.ID, Kind: t.Kind, ProductID: t.ProductID, AmountVND: t.AmountVND, Status: t.Status, CardLast4: t.CardLast4,
		PeriodStart: optional(t.PeriodStart), PeriodEnd: optional(t.PeriodEnd), CreatedAt: isoTime(t.CreatedAt),
	}
	if t.FailureCode != "" {
		b.FailureCode = &t.FailureCode
	}
	if t.Credits != 0 {
		b.Credits = &t.Credits
	}
	return b
}

func (h *Handler) transactions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	before, limit, ok := httpx.PageParams(w, r)
	if !ok {
		return
	}
	productType := r.URL.Query().Get("type")
	switch productType {
	case "", HistoryTopUp, HistorySubscription:
	default:
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidParameter, "type must be topup or subscription")
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	rows, next, err := h.svc.History(r.Context(), p.UserID, productType, before, limit)
	if err != nil {
		h.fail(w, r, "list transactions", err)
		return
	}
	out := struct {
		Items      []transactionBody `json:"items"`
		NextCursor *string           `json:"nextCursor"`
	}{Items: make([]transactionBody, len(rows))}
	for i, t := range rows {
		out.Items[i] = newTransactionBody(t)
	}
	if next > 0 {
		c := httpx.Cursor(next)
		out.NextCursor = &c
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
