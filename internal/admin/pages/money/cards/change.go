package cards

// Nạp thêm tiền hoặc đặt lại số dư của một thẻ: xem lại rồi mới ghi.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

type cardChange struct {
	card   db.VirtualCard
	op     string
	amount int64 // of a top up
}

// cardForm reads and checks a top up or reset form. false = it has answered.
func (h *Page) cardForm(w http.ResponseWriter, r *http.Request) (cardChange, bool) {
	var c cardChange
	if !h.CSRFForm(w, r) {
		return c, false
	}
	card, ok := h.cardByID(w, r, r.PostFormValue("id"))
	if !ok {
		return c, false
	}
	c.card, c.op = card, r.PostFormValue("operation")
	switch c.op {
	case cardReset:
	case cardTopUp:
		typed := strings.TrimSpace(r.PostFormValue("amount"))
		n, err := strconv.ParseInt(typed, 10, 64)
		if err != nil || n < 1 || n > payment.MaxTopUp {
			h.renderCard(w, r, http.StatusBadRequest, card, 0, cardsData{Amount: typed, Error: "Amount must be a whole number of VND from 1 to " + format.VND(payment.MaxTopUp) + "."})
			return c, false
		}
		c.amount = n
	default:
		http.Error(w, "unknown operation", http.StatusBadRequest)
		return c, false
	}
	return c, true
}

func cardTooHigh() string {
	return "Nothing was changed: a card holds at most " + format.VND(payment.MaxBalance) + "."
}

const cardNothingToReset = "Nothing to change: the balance already is the initial one."

// postReview is step one: what will happen; nothing is written.
func (h *Page) postReview(w http.ResponseWriter, r *http.Request) {
	c, ok := h.cardForm(w, r)
	if !ok {
		return
	}
	id := strconv.FormatInt(c.card.ID, 10)
	next := c.card.Balance + c.amount
	title := "Top up card ending " + c.card.Last4() + " with " + format.VND(c.amount)
	note := "The amount is added to whatever the balance is when you confirm."
	if c.op == cardReset {
		if c.card.Balance == c.card.InitialBalance {
			h.renderCard(w, r, http.StatusOK, c.card, 0, cardsData{Notice: cardNothingToReset})
			return
		}
		next = c.card.InitialBalance
		title = "Set card ending " + c.card.Last4() + " back to " + format.VND(next)
		note = "A new line is added to the history; no line is changed. The balance ends at the initial one even if it moves before you confirm."
	}
	if next > payment.MaxBalance {
		h.renderCard(w, r, http.StatusBadRequest, c.card, 0, cardsData{Error: cardTooHigh()})
		return
	}
	nonce, err := form.NewNonce()
	if err != nil {
		h.cardFailed(w, r, err)
		return
	}
	h.renderCards(w, r, http.StatusOK, cardsData{Confirm: &form.Confirm{
		Key: id, Title: title, Action: menu.PathCards + "/apply",
		Changes: []widget.Change{{Name: "Balance", Old: format.VND(c.card.Balance), New: format.VND(next)}},
		Note:    note,
		Fields: []form.Field{
			{Name: "id", Value: id}, {Name: "operation", Value: c.op}, {Name: "amount", Value: strconv.FormatInt(c.amount, 10)}, {Name: "nonce", Value: nonce},
		},
	}}, nil)
}

// postApply is step two: the confirmed change is written once.
func (h *Page) postApply(w http.ResponseWriter, r *http.Request) {
	c, ok := h.cardForm(w, r)
	if !ok {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !form.ValidNonce(nonce) {
		http.Error(w, "bad form, start again from the card page", http.StatusBadRequest)
		return
	}
	res, first, err := h.runs.Do(r.Context(), nonce, func() (any, error) {
		ctx := context.WithoutCancel(r.Context()) // a double click cancels the first request
		rid := httpx.RequestIDFrom(ctx)
		if c.op == cardReset {
			return h.svc.Reset(ctx, c.card.ID, nonce, h.Username, rid)
		}
		return h.svc.TopUp(ctx, c.card.ID, c.amount, nonce, h.Username, rid)
	})
	switch {
	case errors.Is(err, payment.ErrBalanceLimit):
		h.renderCard(w, r, http.StatusBadRequest, c.card, 0, cardsData{Error: cardTooHigh()})
		return
	case errors.Is(err, payment.ErrNothingToReset): // set back between the two steps
		h.renderCard(w, r, http.StatusOK, c.card, 0, cardsData{Notice: cardNothingToReset})
		return
	case err != nil:
		h.cardFailed(w, r, err)
		return
	}
	done := "saved"
	if change, _ := res.(payment.Change); !first || change.Duplicate {
		done = "duplicate"
	}
	http.Redirect(w, r, menu.PathCards+"?"+url.Values{"id": {strconv.FormatInt(c.card.ID, 10)}, "done": {done}}.Encode(), http.StatusSeeOther)
}
