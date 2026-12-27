package rewards

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Handler serves the shop, the cart, the checkout and the collection.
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

// Register adds the routes to mux: a bearer token first, then the flag for
// that user (collection for the collection, rewards for the rest).
func (h *Handler) Register(mux *http.ServeMux) {
	guard := func(flag string, f http.HandlerFunc) http.HandlerFunc {
		return auth.Require(h.auth, h.log, flags.Require(h.flags, flag, f))
	}
	mux.HandleFunc("GET /v1/rewards", guard(flags.Rewards, h.list))
	mux.HandleFunc("GET /v1/me/cart", guard(flags.Rewards, h.cart))
	mux.HandleFunc("PUT /v1/me/cart/items/{rewardId}", guard(flags.Rewards, h.addItem))
	mux.HandleFunc("DELETE /v1/me/cart/items/{rewardId}", guard(flags.Rewards, h.removeItem))
	mux.HandleFunc("POST /v1/me/checkout", guard(flags.Rewards, h.checkout))
	mux.HandleFunc("GET /v1/me/rewards", guard(flags.Collection, h.collection))
}

// answer writes v, or the api.md §7 error of err.
func (h *Handler) answer(w http.ResponseWriter, r *http.Request, what string, v any, err error) {
	var refused *RefusedError
	var poor *credit.InsufficientError
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusOK, v)
	case errors.Is(err, credit.ErrUnknownUser): // deleted while the access token was still valid
		auth.Unauthorized(w, r)
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "Reward not found")
	case errors.Is(err, ErrOwned):
		httpx.WriteErrorDetail(w, r, http.StatusConflict, httpx.ErrorDetail{
			Code: httpx.CodeRewardOwned, Message: "You already have this card", RewardIDs: []int64{rewardID(r)},
		})
	case errors.Is(err, ErrCartFull):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeCartFull, "The cart is full")
	case errors.As(err, &refused): // the reason is the error code
		httpx.WriteErrorDetail(w, r, http.StatusConflict, httpx.ErrorDetail{
			Code: refused.Reason, Message: "These rewards cannot be redeemed as shown", RewardIDs: refused.RewardIDs,
		})
	case errors.As(err, &poor):
		httpx.WriteErrorDetail(w, r, http.StatusConflict, httpx.ErrorDetail{
			Code: httpx.CodeInsufficientCredit, Message: "Not enough credit", Balance: &poor.Balance, Required: &poor.Required,
		})
	default:
		h.log.ErrorContext(r.Context(), what+" failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
	}
}

// begin marks the response as not cacheable and returns the user.
func begin(w http.ResponseWriter, r *http.Request) string {
	w.Header().Set("Cache-Control", "no-store")
	p, _ := auth.PrincipalFrom(r.Context())
	return p.UserID
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	user := begin(w, r)
	list, err := h.svc.List(r.Context(), user)
	h.answer(w, r, "list rewards", list, err)
}

func (h *Handler) cart(w http.ResponseWriter, r *http.Request) {
	user := begin(w, r)
	cart, err := h.svc.Cart(r.Context(), user)
	h.answer(w, r, "read cart", cart, err)
}

// rewardID is the {rewardId} of the path, 0 when it is not a positive number.
func rewardID(r *http.Request) int64 {
	id, err := strconv.ParseInt(r.PathValue("rewardId"), 10, 64)
	if err != nil || id < 1 {
		return 0
	}
	return id
}

func (h *Handler) item(w http.ResponseWriter, r *http.Request, what string, change func(context.Context, string, int64) (Cart, error)) {
	user := begin(w, r)
	id := rewardID(r)
	if id == 0 {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidParameter, "reward id must be a positive number")
		return
	}
	cart, err := change(httpx.WithClient(r.Context(), httpx.ClientOf(r)), user, id)
	h.answer(w, r, what, cart, err)
}

func (h *Handler) addItem(w http.ResponseWriter, r *http.Request) {
	h.item(w, r, "add to cart", h.svc.AddToCart)
}

func (h *Handler) removeItem(w http.ResponseWriter, r *http.Request) {
	h.item(w, r, "remove from cart", h.svc.RemoveFromCart)
}

// checkoutLines checks the items of a checkout body: 1..MaxCheckoutItems
// different rewards, each with the price shown.
func checkoutLines(items []checkoutItem) ([]Line, bool) {
	if len(items) < 1 || len(items) > MaxCheckoutItems {
		return nil, false
	}
	seen := map[int64]bool{}
	lines := make([]Line, len(items))
	for i, it := range items {
		if it.RewardID == nil || it.FinalPrice == nil || *it.RewardID < 1 || *it.FinalPrice < 0 || seen[*it.RewardID] {
			return nil, false
		}
		seen[*it.RewardID] = true
		lines[i] = Line{RewardID: *it.RewardID, FinalPrice: *it.FinalPrice}
	}
	return lines, true
}

type checkoutItem struct {
	RewardID   *int64 `json:"rewardId"`
	FinalPrice *int64 `json:"finalPrice"`
}

func (h *Handler) checkout(w http.ResponseWriter, r *http.Request) {
	user := begin(w, r)
	var body struct {
		CheckoutID string         `json:"checkoutId"`
		Items      []checkoutItem `json:"items"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	var fields []string
	id, ok := httpx.ParseUUID(body.CheckoutID)
	if !ok {
		fields = append(fields, "checkoutId")
	}
	lines, ok := checkoutLines(body.Items)
	if !ok {
		fields = append(fields, "items")
	}
	if fields != nil {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{
			Code: httpx.CodeInvalidBody, Message: "checkoutId must be a UUID, items 1 to 20 different rewards with their finalPrice", Fields: fields,
		})
		return
	}
	order, err := h.svc.Checkout(httpx.WithClient(r.Context(), httpx.ClientOf(r)), user, id, lines)
	h.answer(w, r, "checkout", order, err)
}

func (h *Handler) collection(w http.ResponseWriter, r *http.Request) {
	user := begin(w, r)
	c, err := h.svc.Collection(r.Context(), user)
	h.answer(w, r, "list collection", c, err)
}
