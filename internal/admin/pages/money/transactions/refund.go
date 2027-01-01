package transactions

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	ledger "github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

// refundForm reads the CSRF token and the transaction of a refund step. false =
// it has answered.
func (h *Page) refundForm(w http.ResponseWriter, r *http.Request) (payment.TransactionDetail, txView, bool) {
	if !h.CSRFForm(w, r) {
		return payment.TransactionDetail{}, txView{}, false
	}
	t, ok := h.transactionByID(w, r, r.PostFormValue("id"))
	return t, newTxView(r.PostFormValue), ok
}

// postReview is step one: what will happen; nothing is written.
func (h *Page) postReview(w http.ResponseWriter, r *http.Request) {
	t, v, ok := h.refundForm(w, r)
	if !ok {
		return
	}
	if t.Refunded() {
		h.renderTxDetail(w, r, http.StatusOK, t, transactionsData{View: v, Notice: txNotices["duplicate"]})
		return
	}
	if err := payment.RefundBlock(t.Line.PaymentTransaction); err != nil {
		// The page itself says why.
		h.renderTxDetail(w, r, http.StatusBadRequest, t, transactionsData{View: v, Error: "Nothing was changed: this transaction can not be refunded."})
		return
	}
	a, _, err := h.credits.Account(r.Context(), t.Line.UserID)
	if err != nil {
		h.transactionsFailed(w, r, err)
		return
	}
	if a.Balance < t.Line.Credits {
		h.renderTxDetail(w, r, http.StatusBadRequest, t, transactionsData{View: v, Error: txNotEnough(a.Balance, t.Line.Credits)})
		return
	}
	card, found, err := h.cards.Card(r.Context(), t.Line.CardID)
	if err != nil || !found {
		h.transactionsFailed(w, r, errors.Join(err, payment.ErrUnknownCard))
		return
	}
	nonce, err := form.NewNonce()
	if err != nil {
		h.transactionsFailed(w, r, err)
		return
	}
	bought := widget.Change{Name: "Credit", Old: strconv.FormatInt(a.Balance, 10), New: strconv.FormatInt(a.Balance-t.Line.Credits, 10)}
	if t.Line.Kind != payment.KindTopUpPurchase {
		bought = widget.Change{Name: "Plan", Old: "not the running period", New: "unchanged"}
		if t.EndsPlan {
			bought = widget.Change{Name: "Plan", Old: "running", New: "ends now"}
		}
	}
	h.renderTransactions(w, r, http.StatusOK, transactionsData{View: v, Confirm: &form.Confirm{
		Title:  "Refund " + text.VND(t.Line.AmountVND) + " (" + t.Line.ProductID + ")",
		Action: menu.PathTransactions + "/apply",
		Key:    v.url("id", t.Line.ID), // of the Cancel button
		Changes: []widget.Change{
			{Name: "Card ending " + t.Line.CardLast4, Old: text.VND(card.Balance), New: text.VND(card.Balance + t.Line.AmountVND)},
			bought,
		},
		Note:   format.MaskEmail(t.Line.Email) + ". The whole amount goes back and a new line is added; no line is changed. This can not be undone.",
		Fields: append(v.fields(), form.Field{Name: "id", Value: t.Line.ID}, form.Field{Name: "nonce", Value: nonce}),
	}}, nil)
}

// postApply is step two: the confirmed refund, done once.
func (h *Page) postApply(w http.ResponseWriter, r *http.Request) {
	t, v, ok := h.refundForm(w, r)
	if !ok {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !form.ValidNonce(nonce) {
		http.Error(w, "bad form, start again from the transaction page", http.StatusBadRequest)
		return
	}
	res, first, err := h.runs.Do(r.Context(), t.Line.ID+":"+nonce, func() (any, error) {
		ctx := context.WithoutCancel(r.Context()) // a double click cancels the first request
		return h.svc.Refund(ctx, t.Line.ID, h.Actor(ctx), httpx.RequestIDFrom(ctx))
	})
	var short *ledger.InsufficientError
	msg := ""
	switch {
	case errors.As(err, &short): // spent between the two steps
		msg = txNotEnough(short.Balance, short.Required)
	case errors.Is(err, payment.ErrNotRefundable), errors.Is(err, payment.ErrAccountGone):
		msg = "Nothing was changed: this transaction can not be refunded."
	case err != nil:
		h.transactionsFailed(w, r, err)
		return
	}
	if msg != "" {
		if t, ok = h.transactionByID(w, r, t.Line.ID); ok {
			h.renderTxDetail(w, r, http.StatusBadRequest, t, transactionsData{View: v, Error: msg})
		}
		return
	}
	done := "saved"
	if out, _ := res.(payment.Refunded); !first || out.Duplicate {
		done = "duplicate"
	}
	http.Redirect(w, r, v.url("id", t.Line.ID, "done", done), http.StatusSeeOther) //nolint:gosec // G710: a path of this dashboard, the values are encoded or checked above
}
